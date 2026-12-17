"""构建 Deck 正式包并在 macOS 上原子安装。"""
import ctypes
import fcntl
import hashlib
import json
import os
from pathlib import Path
import plistlib
import shutil
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[1]
APPS = Path('/Applications/我的应用')
RENAME_SWAP = 0x02  # macOS sys/stdio.h
RENAME_EXCL = 0x04


def build_env():
    # 部分 PATH 中排在前面的 node 实际指向 Bun，npm 和 Vite 需要真正的 Node。
    for directory in dict.fromkeys(os.get_exec_path()):
        node = Path(directory) / 'node'
        if not node.is_absolute() or not node.is_file() or not os.access(node, os.X_OK):
            continue
        probe = subprocess.run([node, '-p', 'process.versions.bun ? "bun" : process.release.name'],
                               capture_output=True, text=True, timeout=10)
        if probe.returncode == 0 and probe.stdout.strip() == 'node':
            path = directory + os.pathsep + os.environ['PATH']
            if shutil.which('npm', path=path):
                return dict(os.environ, PATH=path, GOFLAGS='')
    raise RuntimeError('请在 PATH 中提供 Node.js 和 npm')


def build(out):
    env = build_env()
    if not (ROOT / 'frontend/node_modules').is_dir():
        subprocess.run(['npm', '--prefix', 'frontend', 'ci'], cwd=ROOT, env=env, check=True)
    arch = subprocess.check_output(['go', 'env', 'GOHOSTARCH'], cwd=ROOT, env=env, text=True).strip()
    subprocess.run(['go', 'tool', 'mygo', 'build', '-platform', f'darwin/{arch}',
                    '-skip-dmg', '-sign', '-', '-o', out], cwd=ROOT, env=env, check=True)
    return out / f'darwin-{arch}' / 'Deck.app'


def verify(app, version=None):
    contents = app / 'Contents'
    plist = contents / 'Info.plist'
    binary = contents / 'MacOS/Deck'
    icon = contents / 'Resources/AppIcon.icns'
    for path in (app, contents, binary.parent, icon.parent):
        if path.is_symlink() or not path.is_dir():
            raise RuntimeError(f'应用目录无效或为符号链接，停止部署 {path}')
    for path in (plist, binary, icon):
        if path.is_symlink() or not path.is_file() or not path.stat().st_size:
            raise RuntimeError(f'应用文件缺失或无效 {path}')
    info = plistlib.loads(plist.read_bytes())
    if (not isinstance(info, dict) or info.get('CFBundleIdentifier') != 'com.personal.deck'
            or info.get('CFBundleExecutable') != 'Deck' or not os.access(binary, os.X_OK)
            or info.get('CFBundlePackageType') != 'APPL' or info.get('CFBundleIconFile') != icon.name):
        raise RuntimeError(f'无法确认 Deck 应用身份，停止部署 {app}')
    if version is not None and info.get('CFBundleShortVersionString') != version:
        raise RuntimeError(f'构建版本与 mygo.json 不一致 {app}')
    subprocess.run(['/usr/bin/codesign', '--verify', '--deep', '--strict', app], check=True)
    return hashlib.sha256(binary.read_bytes()).hexdigest()


def check_idle():
    result = subprocess.run(['/usr/bin/pgrep', '-x', 'Deck'], stdout=subprocess.DEVNULL)
    if result.returncode == 0:
        raise RuntimeError('Deck 正在运行，请正常退出后重试')
    if result.returncode != 1:
        raise RuntimeError('无法检查 Deck 运行状态')


def rename(src, dst, flag):
    renamex = ctypes.CDLL(None, use_errno=True).renamex_np
    renamex.argtypes = [ctypes.c_char_p, ctypes.c_char_p, ctypes.c_uint]
    if renamex(os.fsencode(src), os.fsencode(dst), flag) != 0:
        err = ctypes.get_errno()
        raise OSError(err, os.strerror(err), str(dst))


def deploy(apps):
    if sys.platform != 'darwin' or apps.is_symlink():
        raise RuntimeError('需要 macOS 和非符号链接的安装目录')
    apps.mkdir(exist_ok=True)
    target = apps / 'Deck.app'
    version = json.loads((ROOT / 'mygo.json').read_text())['version']
    fd = os.open(apps, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        # 两个客户端同时调用时只允许一个构建、安装和回滚。
        fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
        check_idle()
        out = Path(tempfile.mkdtemp(prefix='.Deck-', dir=apps))
        cleanup = True
        try:
            staged = build(out)
            digest = verify(staged, version)
            new = staged.lstat()
            old = target.lstat() if os.path.lexists(target) else None
            if old:
                verify(target)
            check_idle()
            # 同卷交换后旧包仍在 staged。其他安装程序可能不遵守本脚本的锁。
            flag = RENAME_SWAP if old else RENAME_EXCL
            rename(staged, target, flag)
            cleanup = False
            try:
                if old and not os.path.samestat(old, staged.lstat()):
                    raise RuntimeError('验签期间安装目标已被更换')
                if verify(target, version) != digest or not os.path.samestat(new, target.lstat()):
                    raise RuntimeError('已安装程序与构建产物不一致')
            except BaseException:
                try:
                    if not os.path.samestat(new, target.lstat()):
                        raise OSError('安装目录已发生变化')
                    rename(target, staged, flag)
                except OSError as error:
                    raise RuntimeError(f'回滚失败，请保留并检查 {out} 和 {target}') from error
                cleanup = True
                raise
            cleanup = True
        finally:
            if cleanup:
                shutil.rmtree(out)
    finally:
        os.close(fd)
    print(f'已{"覆盖" if old else "新增"} {target}，版本 {version}，签名验证通过，SHA-256 {digest}')


if __name__ == '__main__':
    if len(sys.argv) != 1:
        sys.exit('用法：python3 -I scripts/deploy_local.py')
    try:
        deploy(APPS)
    except (RuntimeError, OSError, ValueError, plistlib.InvalidFileException, subprocess.SubprocessError) as error:
        sys.exit(f'部署失败，{error}')
