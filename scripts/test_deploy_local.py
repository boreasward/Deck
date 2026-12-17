"""在临时目录用真正的 macOS 签名和目录交换测试部署。"""
import json
from pathlib import Path
import plistlib
import runpy
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch


@unittest.skipUnless(sys.platform == 'darwin', '需要 macOS')
class DeployTests(unittest.TestCase):
    def setUp(self):
        script = Path(__file__).with_name('deploy_local.py')
        self.assertTrue(script.is_file(), '缺少本地部署入口')
        self.deploy = runpy.run_path(str(script))['deploy']
        self.version = json.loads((script.parents[1] / 'mygo.json').read_text())['version']
        tmp = tempfile.TemporaryDirectory(prefix='Deck 测试 ')
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.apps = self.root / '我的应用'
        self.app = self.apps / 'Deck.app'
        self.binary = self.app / 'Contents/MacOS/Deck'
        self.fixture = self.root / 'fixture'
        subprocess.run(['xcrun', 'clang', '-x', 'c', '-', '-o', self.fixture],
                       input=b'int main(void){return 0;}', check=True)
        self.hooks = {'build': self.build, 'check_idle': lambda: None}

    def bundle(self, path, identifier='com.personal.deck', old=False):
        contents = path / 'Contents'
        (contents / 'MacOS').mkdir(parents=True)
        (contents / 'Resources').mkdir()
        shutil.copy(self.fixture, contents / 'MacOS/Deck')
        (contents / 'Resources/AppIcon.icns').write_bytes(b'icon')
        if old:
            (contents / 'Resources/obsolete').touch()
        info = dict(CFBundleIdentifier=identifier, CFBundleExecutable='Deck',
                    CFBundleShortVersionString='0.0.1' if old else self.version,
                    CFBundlePackageType='APPL', CFBundleIconFile='AppIcon.icns')
        (contents / 'Info.plist').write_bytes(plistlib.dumps(info))
        subprocess.run(['/usr/bin/codesign', '--sign', '-', '--force', path], check=True,
                       stderr=subprocess.PIPE)
        return path

    def build(self, out):
        return self.bundle(out / 'Deck.app')

    def install(self, **hooks):
        with patch.dict(self.deploy.__globals__, {**self.hooks, **hooks}):
            self.deploy(self.apps)

    def test_new_then_replace_entire_bundle(self):
        self.install()
        self.assertTrue(self.binary.is_file())
        self.app.rename(self.apps / 'Other.app')
        self.bundle(self.app, old=True)
        self.install()
        self.assertFalse((self.app / 'Contents/Resources/obsolete').exists())
        self.assertTrue((self.apps / 'Other.app/Contents/MacOS/Deck').is_file())
        self.assertEqual(sorted(p.name for p in self.apps.iterdir()), ['Deck.app', 'Other.app'])

    def test_protect_foreign_file_and_link(self):
        self.apps.mkdir()
        self.app.write_text('keep')
        with self.assertRaises(RuntimeError):
            self.install()
        self.assertEqual(self.app.read_text(), 'keep')
        self.app.unlink()
        self.app.symlink_to(self.bundle(self.root / 'Other.app'))
        with self.assertRaises(RuntimeError):
            self.install()
        self.assertTrue(self.app.is_symlink())
        self.app.unlink()
        self.bundle(self.app, 'example.other')
        original = self.app.stat().st_ino
        with self.assertRaises(RuntimeError):
            self.install()
        self.assertEqual(original, self.app.stat().st_ino)

    def test_reject_symlink_parent(self):
        self.apps.symlink_to(self.root)
        with self.assertRaises(RuntimeError):
            self.install()
        self.assertFalse(self.app.exists())

    def test_another_installer_replaces_target_during_swap(self):
        self.bundle(self.app, old=True)
        other = self.bundle(self.root / 'Other.app', 'example.other')
        original = other.stat().st_ino
        rename = self.deploy.__globals__['rename']

        def concurrent_rename(src, dst, flag):
            if dst == self.app:
                self.app.rename(self.root / 'Previous.app')
                other.rename(self.app)
            rename(src, dst, flag)

        with self.assertRaises(RuntimeError):
            self.install(rename=concurrent_rename)
        self.assertEqual(self.app.stat().st_ino, original)

    def test_failed_rollback_keeps_old_bundle(self):
        self.bundle(self.app, old=True)
        original = self.app.stat().st_ino
        rename = self.deploy.__globals__['rename']

        def break_rollback(src, dst, flag):
            if src == self.app:
                raise OSError('模拟回滚失败')
            rename(src, dst, flag)
            self.binary.unlink()

        with self.assertRaisesRegex(RuntimeError, '回滚失败'):
            self.install(rename=break_rollback)
        backups = list(self.apps.glob('.Deck-*/Deck.app'))
        self.assertEqual([p.stat().st_ino for p in backups], [original])

    def test_failures_preserve_original(self):
        self.bundle(self.app, old=True)
        original = self.app.stat().st_ino

        def fail(*args):
            raise RuntimeError('模拟失败')

        def corrupt(out):
            app = self.build(out)
            (app / 'Contents/Resources/AppIcon.icns').write_bytes(b'changed')
            return app

        verify = self.deploy.__globals__['verify']

        def fail_after_swap(path, *args, **kwargs):
            if path == self.app and path.stat().st_ino != original:
                raise RuntimeError('模拟安装后校验失败')
            return verify(path, *args, **kwargs)

        for hooks in [dict(build=fail), dict(build=corrupt), dict(check_idle=fail),
                      dict(verify=fail_after_swap), dict(build=lambda d: self.bundle(d / 'Deck.app', old=True))]:
            with self.subTest(hooks=hooks):
                with self.assertRaises((RuntimeError, subprocess.CalledProcessError)):
                    self.install(**hooks)
                self.assertEqual(self.app.stat().st_ino, original)
                self.assertTrue((self.app / 'Contents/Resources/obsolete').exists())
                self.assertEqual(list(self.apps.iterdir()), [self.app])


if __name__ == '__main__':
    unittest.main()
