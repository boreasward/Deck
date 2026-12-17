package localdb

import "strings"

const (
	// appID 是 Deck 数据库在 SQLite 文件头中的应用标识 "DECK"。
	appID = 0x4445434b
	// schemaVersion 是当前数据库结构版本（PRAGMA user_version）。
	schemaVersion = 1
)

type schemaColumn struct {
	name    string
	typ     string
	notNull bool
	pk      int
}

type schemaTable struct {
	name    string
	columns []schemaColumn
}

// schemaTables 描述首版受管表结构，用于打开既有文件时拒绝无关数据库。
var schemaTables = []schemaTable{
	{
		name: "day_prefs",
		columns: []schemaColumn{
			{name: "vault_hash", typ: "TEXT", notNull: true, pk: 1},
			{name: "day", typ: "TEXT", notNull: true, pk: 2},
			{name: "folded_json", typ: "TEXT", notNull: true},
			{name: "expanded", typ: "INTEGER", notNull: true},
			{name: "ignored", typ: "INTEGER", notNull: true},
		},
	},
	{
		name: "runtime_cache",
		columns: []schemaColumn{
			{name: "kind", typ: "TEXT", notNull: true, pk: 1},
			{name: "executable", typ: "TEXT", notNull: true},
			{name: "version", typ: "TEXT", notNull: true},
			{name: "models_json", typ: "TEXT", notNull: true},
			{name: "default_model", typ: "TEXT", notNull: true},
			{name: "source", typ: "TEXT", notNull: true},
			{name: "complete", typ: "INTEGER", notNull: true},
			{name: "refreshed_at", typ: "INTEGER", notNull: true},
		},
	},
}

// schemaStatements 是首版建表语句；所有列显式声明 NOT NULL。
var schemaStatements = []string{
	`CREATE TABLE day_prefs (
		vault_hash TEXT NOT NULL,
		day TEXT NOT NULL,
		folded_json TEXT NOT NULL,
		expanded INTEGER NOT NULL,
		ignored INTEGER NOT NULL,
		PRIMARY KEY (vault_hash, day)
	)`,
	`CREATE TABLE runtime_cache (
		kind TEXT NOT NULL PRIMARY KEY,
		executable TEXT NOT NULL,
		version TEXT NOT NULL,
		models_json TEXT NOT NULL,
		default_model TEXT NOT NULL,
		source TEXT NOT NULL,
		complete INTEGER NOT NULL,
		refreshed_at INTEGER NOT NULL
	)`,
}

func sameColumn(got, want schemaColumn) bool {
	return got.name == want.name &&
		strings.EqualFold(got.typ, want.typ) &&
		got.notNull == want.notNull &&
		got.pk == want.pk
}
