package localdb

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"deck/internal/probe"
)

func encodeModels(models []string) (string, error) {
	if models == nil {
		models = []string{}
	}
	raw, err := json.Marshal(models)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func decodeModels(raw string) ([]string, error) {
	var models []string
	if err := json.Unmarshal([]byte(raw), &models); err != nil {
		return nil, fmt.Errorf("解析模型缓存: %w", err)
	}
	if models == nil {
		models = []string{}
	}
	return models, nil
}

// ReadCatalog 读取指定运行时最近一次成功发现结果；无记录时 ok 为 false。
// 缓存仅表示上次成功结果与时间，不代表当前程序在线或模型可用。
func (d *DB) ReadCatalog(ctx context.Context, kind string) (probe.Catalog, bool, error) {
	db, err := d.handle()
	if err != nil {
		return probe.Catalog{}, false, err
	}
	var c probe.Catalog
	var modelsJSON string
	var complete int
	err = db.QueryRowContext(ctx, `
SELECT kind, executable, version, models_json, default_model, source, complete, refreshed_at
FROM runtime_cache WHERE kind = ?`, kind).
		Scan(&c.Kind, &c.Executable, &c.Version, &modelsJSON, &c.DefaultModel, &c.Source, &complete, &c.RefreshedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return probe.Catalog{}, false, nil
	}
	if err != nil {
		return probe.Catalog{}, false, fmt.Errorf("读取运行时缓存: %w", classifyDBError(d.path, err))
	}
	models, err := decodeModels(modelsJSON)
	if err != nil {
		return probe.Catalog{}, false, fmt.Errorf("读取运行时缓存: %w", err)
	}
	c.Models = models
	c.Complete = complete != 0
	return c, true, nil
}

// WriteCatalog 覆盖保存一次成功发现结果。
func (d *DB) WriteCatalog(ctx context.Context, c probe.Catalog) error {
	db, err := d.handle()
	if err != nil {
		return err
	}
	models, err := encodeModels(c.Models)
	if err != nil {
		return fmt.Errorf("写入运行时缓存: %w", err)
	}
	_, err = db.ExecContext(ctx, `
INSERT INTO runtime_cache(kind, executable, version, models_json, default_model, source, complete, refreshed_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(kind) DO UPDATE SET
  executable = excluded.executable,
  version = excluded.version,
  models_json = excluded.models_json,
  default_model = excluded.default_model,
  source = excluded.source,
  complete = excluded.complete,
  refreshed_at = excluded.refreshed_at`,
		c.Kind, c.Executable, c.Version, models, c.DefaultModel, c.Source, boolInt(c.Complete), c.RefreshedAt)
	if err != nil {
		return fmt.Errorf("写入运行时缓存: %w", classifyDBError(d.path, err))
	}
	return nil
}
