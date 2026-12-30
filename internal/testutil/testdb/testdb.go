package testdb

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/mattn/go-sqlite3"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/madousho-ai/madoumaki/internal/config"
	"github.com/madousho-ai/madoumaki/internal/store"
)

func Open(t testing.TB) *gorm.DB {
	t.Helper()
	return open(t, dbConfig(t, false))
}

func OpenPair(t testing.TB) (*gorm.DB, *gorm.DB) {
	t.Helper()
	cfg := dbConfig(t, true)
	return open(t, cfg), open(t, cfg)
}

func dbConfig(t testing.TB, pair bool) config.Database {
	t.Helper()
	switch d := os.Getenv("MADOUMAKI_TEST_DB"); d {
	case "", "sqlite":
		return config.Database{Driver: "sqlite", DSN: sqliteDB(t, pair)}
	case "postgres":
		return config.Database{Driver: "postgres", DSN: pgDB(t)}
	default:
		t.Fatalf("unknown MADOUMAKI_TEST_DB %q", d)
	}
	return config.Database{}
}

func open(t testing.TB, cfg config.Database) *gorm.DB {
	t.Helper()
	db, err := store.Connect(cfg)
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { closeDB(db) })
	return db
}

func closeDB(db *gorm.DB) {
	if sqlDB, err := db.DB(); err == nil {
		_ = sqlDB.Close()
	}
}

func randName(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

// 迁移只在模板上做一次，每个测试从模板复制。模板按空表准备：默认模板由 store 自己的测试覆盖
func prepareTemplate(cfg config.Database) (*gorm.DB, error) {
	db, err := store.Open(cfg)
	if err != nil {
		return nil, err
	}
	if err := db.Where("1 = 1").Delete(&store.LLMUpstreamTemplate{}).Error; err != nil {
		closeDB(db)
		return nil, fmt.Errorf("clear default templates: %w", err)
	}
	return db, nil
}

// memdb 而不是 cache=shared：共享缓存是表级锁，两个连接并发会直接报 SQLITE_LOCKED，不走 busy_timeout。
// 名字以 / 开头的 memdb 在进程内的连接之间共享，最后一个连接关掉时库就没了
func memDSN(name string) string { return "file:/" + name + "?vfs=memdb" }

var sqliteTpl struct {
	once sync.Once
	mu   sync.Mutex
	db   *gorm.DB
	err  error
}

func sqliteDB(t testing.TB, pair bool) string {
	t.Helper()
	sqliteTpl.once.Do(func() {
		sqliteTpl.db, sqliteTpl.err = prepareTemplate(config.Database{Driver: "sqlite", DSN: memDSN(randName("tpl_"))})
	})
	if sqliteTpl.err != nil {
		t.Fatalf("prepare sqlite template: %v", sqliteTpl.err)
	}
	dsn := memDSN(randName("t_"))
	if pair {
		// memdb 不支持 WAL，两个句柄的测试正是在测 WAL 下读不等写，所以这里用临时目录里的文件
		dsn = filepath.Join(t.TempDir(), "test.db")
	}
	// 这个连接一直占着，库才活到 Cleanup；测试自己的句柄出错被连接池丢掉也不会把库带走
	holder, err := store.Connect(config.Database{Driver: "sqlite", DSN: dsn})
	if err != nil {
		t.Fatalf("open sqlite test db: %v", err)
	}
	t.Cleanup(func() { closeDB(holder) })
	ctx := context.Background()
	hdb, _ := holder.DB()
	dst, err := hdb.Conn(ctx)
	if err != nil {
		t.Fatalf("pin sqlite test db: %v", err)
	}
	t.Cleanup(func() { _ = dst.Close() })
	if err := copySQLite(ctx, dst); err != nil {
		t.Fatalf("copy sqlite template: %v", err)
	}
	return dsn
}

func copySQLite(ctx context.Context, dst *sql.Conn) error {
	sqliteTpl.mu.Lock()
	defer sqliteTpl.mu.Unlock()
	tdb, err := sqliteTpl.db.DB()
	if err != nil {
		return err
	}
	src, err := tdb.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	return dst.Raw(func(d any) error {
		return src.Raw(func(s any) error {
			b, err := d.(*sqlite3.SQLiteConn).Backup("main", s.(*sqlite3.SQLiteConn), "main")
			if err != nil {
				return err
			}
			if _, err := b.Step(-1); err != nil {
				_ = b.Finish()
				return err
			}
			return b.Finish()
		})
	})
}

var pgTpl struct {
	once  sync.Once
	admin *gorm.DB
	base  *url.URL
	name  string
	err   error
}

func pgDSNFor(base *url.URL, dbname string) string {
	u := *base
	u.Path = "/" + dbname
	return u.String()
}

func initPG() error {
	raw := os.Getenv("MADOUMAKI_TEST_PG_DSN")
	if raw == "" {
		return errors.New("MADOUMAKI_TEST_PG_DSN is required when MADOUMAKI_TEST_DB=postgres")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" {
		return fmt.Errorf("MADOUMAKI_TEST_PG_DSN must be a postgres:// URL: %w", err)
	}
	admin, err := gorm.Open(postgres.Open(raw), &gorm.Config{})
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	name := randName("tpl_")
	if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
		return fmt.Errorf("create template database: %w", err)
	}
	tpl, err := prepareTemplate(config.Database{Driver: "postgres", DSN: pgDSNFor(u, name)})
	if err != nil {
		return err
	}
	// CREATE DATABASE ... TEMPLATE 要求模板上没有任何连接
	closeDB(tpl)
	pgTpl.admin, pgTpl.base, pgTpl.name = admin, u, name
	return nil
}

func pgDB(t testing.TB) string {
	t.Helper()
	pgTpl.once.Do(func() { pgTpl.err = initPG() })
	if pgTpl.err != nil {
		t.Fatalf("prepare postgres template: %v", pgTpl.err)
	}
	name := randName("t_")
	if err := pgTpl.admin.Exec("CREATE DATABASE " + name + " TEMPLATE " + pgTpl.name).Error; err != nil {
		t.Fatalf("create test database: %v", err)
	}
	t.Cleanup(func() { _ = pgTpl.admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)").Error })
	return pgDSNFor(pgTpl.base, name)
}
