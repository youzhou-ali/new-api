// Command pg2mysql copies a stopped Cube relay's existing ledger into a
// pre-provisioned, empty RDS database. It never issues DDL or changes the source.
package main

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
)

//go:embed schema.sql
var schemaSQL string

const targetDB = "cube_relay_prod"

type validationError string

func (e validationError) Error() string { return string(e) }

func main() {
	if len(os.Args) != 2 || !slices.Contains([]string{"check", "copy", "verify"}, os.Args[1]) {
		fmt.Fprintln(os.Stderr, "usage: pg2mysql check|copy|verify")
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	if err := run(ctx, os.Args[1]); err != nil {
		// Driver messages can contain credentials, duplicate keys or entire ledger rows.
		var validation validationError
		var my *mysql.MySQLError
		var pg *pgconn.PgError
		switch {
		case errors.As(err, &validation):
			fmt.Fprintln(os.Stderr, validation)
		case errors.As(err, &my):
			fmt.Fprintf(os.Stderr, "MySQL error %d\n", my.Number)
		case errors.As(err, &pg):
			fmt.Fprintf(os.Stderr, "PostgreSQL error %s\n", pg.Code)
		case errors.Is(err, context.DeadlineExceeded):
			fmt.Fprintln(os.Stderr, "operation timed out")
		}
		if os.Args[1] == "copy" {
			fmt.Fprintln(os.Stderr, "copy failed; if commit was attempted, run verify before taking any further action")
		} else {
			fmt.Fprintln(os.Stderr, "read-only check failed")
		}
		os.Exit(1)
	}
}

func run(ctx context.Context, mode string) error {
	m, err := mysql.ParseDSN(os.Getenv("SQL_DSN"))
	if err != nil || m.DBName != targetDB || m.MultiStatements || !m.ParseTime || m.Loc != time.UTC {
		return validationError("invalid target DSN")
	}
	p, err := pgx.ParseConfig("")
	if err != nil || p.Database != "newapi" {
		return validationError("invalid source DSN")
	}
	p.RuntimeParams["timezone"] = "UTC"
	src := stdlib.OpenDB(*p)
	defer src.Close()
	dst, err := sql.Open("mysql", m.FormatDSN())
	if err != nil {
		return err
	}
	defer dst.Close()
	return migrate(ctx, src, dst, mode)
}

func migrate(ctx context.Context, src, dst *sql.DB, mode string) error {
	source, err := src.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return err
	}
	defer source.Rollback()
	target, err := dst.BeginTx(ctx, &sql.TxOptions{ReadOnly: mode != "copy", Isolation: sql.LevelSerializable})
	if err != nil {
		return err
	}
	defer target.Rollback()
	fmt.Println("checking source ledger and target database")
	var ready bool
	err = source.QueryRowContext(ctx, `
        SELECT current_database()='newapi'
        AND EXISTS (SELECT 1 FROM public.setups)
        AND EXISTS (SELECT 1 FROM public.users WHERE id=1 AND role=100 AND status=1 AND deleted_at IS NULL)
        AND EXISTS (SELECT 1 FROM public.options WHERE key='LegacyAccessTokenRetireAt' AND value ~ '^[1-9][0-9]*$')
        AND EXISTS (SELECT 1 FROM public.user_access_tokens WHERE user_id=1 AND (expires_at<=0 OR expires_at>extract(epoch FROM now())))
        AND EXISTS (SELECT 1 FROM public.tokens WHERE user_id=1 AND status=1 AND deleted_at IS NULL)
        AND EXISTS (SELECT 1 FROM public.logs)
        AND EXISTS (SELECT 1 FROM public.token_quota_grants)
        AND NOT EXISTS (SELECT 1 FROM public.tokens t LEFT JOIN public.users u ON u.id=t.user_id WHERE u.id IS NULL)
        AND NOT EXISTS (SELECT 1 FROM public.token_quota_grants g LEFT JOIN public.tokens t ON t.id=g.token_id AND t.user_id=g.user_id WHERE t.id IS NULL)
        AND NOT EXISTS (SELECT 1 FROM public.tasks WHERE status IS NULL OR status NOT IN ('SUCCESS','FAILURE'))`).Scan(&ready)
	if err != nil {
		return err
	}
	if !ready {
		return validationError("invalid source ledger or pending tasks")
	}
	var db, sqlMode string
	if err := target.QueryRowContext(ctx, "SELECT DATABASE(), @@SESSION.sql_mode").Scan(&db, &sqlMode); err != nil {
		return err
	}
	if db != targetDB || !strings.Contains(sqlMode, "STRICT_") {
		return validationError("unexpected target or non-strict session")
	}
	tables, err := checkSchema(ctx, source, target, mode == "verify")
	if err != nil {
		return err
	}
	total := 0
	for _, name := range tables {
		fmt.Printf("%s %s: ", mode, name)
		n, err := transferTable(ctx, source, target, name, mode)
		if err != nil {
			return err
		}
		total += n
		fmt.Printf("%d rows OK\n", n)
	}
	if mode == "copy" {
		fmt.Println("verified all tables; committing once")
		if err := target.Commit(); err != nil {
			return err
		}
	}
	fmt.Printf("%s complete: %d tables, %d rows\n", mode, len(tables), total)
	return nil
}

var tableDDL = regexp.MustCompile("(?ms)^CREATE TABLE `([a-z_]+)` \\(.*?\\) ENGINE=InnoDB[^;]*;")
var nextID = regexp.MustCompile(" AUTO_INCREMENT=[0-9]+")

func normalizeDDL(ddl string) string {
	// SHOW CREATE expands an explicit per-column COLLATE on a reimport.
	ddl = strings.ReplaceAll(nextID.ReplaceAllString(ddl, ""), " CHARACTER SET utf8mb4 COLLATE utf8mb4_bin", " COLLATE utf8mb4_bin")
	// Index declaration order is not significant. Preserve composite column order.
	var fields, indexes []string
	for line := range strings.SplitSeq(ddl, "\n") {
		if strings.HasPrefix(line, "  KEY ") || strings.HasPrefix(line, "  UNIQUE KEY ") {
			indexes = append(indexes, strings.TrimSuffix(line, ","))
		} else {
			fields = append(fields, line)
		}
	}
	slices.Sort(indexes)
	return strings.Join(append(fields, indexes...), "\n")
}

func checkSchema(ctx context.Context, src, dst *sql.Tx, verify bool) ([]string, error) {
	matches := tableDDL.FindAllStringSubmatch(schemaSQL, -1)
	if len(matches) != 39 {
		return nil, validationError("bad bundled schema")
	}
	for _, q := range []struct {
		tx    *sql.Tx
		query string
	}{
		{src, "SELECT count(*) FROM information_schema.tables WHERE table_schema='public' AND table_type='BASE TABLE'"},
		{dst, "SELECT count(*) FROM information_schema.tables WHERE table_schema=DATABASE()"},
	} {
		var n int
		if err := q.tx.QueryRowContext(ctx, q.query).Scan(&n); err != nil {
			return nil, err
		}
		if n != len(matches) {
			return nil, validationError("unexpected table set")
		}
	}
	var names []string
	for _, m := range matches {
		name := m[1]
		var table, ddl string
		if err := dst.QueryRowContext(ctx, "SHOW CREATE TABLE `"+name+"`").Scan(&table, &ddl); err != nil {
			return nil, err
		}
		if table != name || normalizeDDL(ddl+";") != normalizeDDL(m[0]) {
			fmt.Fprintln(os.Stderr, "schema mismatch:", name)
			return nil, validationError("unexpected DDL")
		}
		if !verify {
			var one int
			err := dst.QueryRowContext(ctx, "SELECT 1 FROM `"+name+"` LIMIT 1").Scan(&one)
			if err == nil {
				fmt.Fprintln(os.Stderr, "target is not empty:", name)
				return nil, validationError("nonempty target")
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return nil, err
			}
		}
		names = append(names, name)
	}
	return names, nil
}
