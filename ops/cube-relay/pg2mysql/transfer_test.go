package main

import (
	"context"
	"database/sql"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestJSONFingerprint(t *testing.T) {
	a, err := canonicalJSON([]byte(`{"sequence":9007199254740993, "values":[12.50, null, "\u4e2d"]}`))
	require.NoError(t, err)
	b, err := canonicalJSON([]byte(`{"values":[1.25e1,null,"中"],"sequence":9007199254740993}`))
	require.NoError(t, err)
	assert.Equal(t, a, b)
	assert.Contains(t, string(a), "9007199254740993")
}

func TestPostgresCopyAndVerification(t *testing.T) {
	pg, mysql := os.Getenv("TEST_POSTGRES_DSN"), os.Getenv("TEST_MYSQL_DSN")
	if pg == "" || mysql == "" {
		t.Skip("set TEST_POSTGRES_DSN and TEST_MYSQL_DSN to disposable databases")
	}
	ctx := context.Background()
	source, err := sql.Open("pgx", pg)
	require.NoError(t, err)
	defer source.Close()
	target, err := sql.Open("mysql", mysql)
	require.NoError(t, err)
	defer target.Close()
	src, err := source.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer src.Rollback()
	dst, err := target.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer dst.Rollback()
	const name = "test_cube_relay_copy"
	_, err = src.Exec(`CREATE TABLE public.test_cube_relay_copy (id bigint PRIMARY KEY, note text, fixed char(32), active boolean, deadline timestamptz, info json, quota numeric)`)
	require.NoError(t, err)
	_, err = src.Exec(`INSERT INTO public.test_cube_relay_copy
        SELECT n, CASE WHEN n=1 THEN NULL WHEN n=2 THEN '' ELSE '测试🙂' END,
        CASE WHEN n=1 THEN '' ELSE 'partial' END, n%2=0,'2026-12-12 00:00:00.123456+08','{"big":9007199254740993,"s":"x"}',5000000000.25
        FROM generate_series(1,401) n`)
	require.NoError(t, err)
	_, err = dst.Exec(`CREATE TEMPORARY TABLE test_cube_relay_copy (quota decimal(18,6),info json, deadline datetime(6),active tinyint(1),fixed char(32),note text,id bigint primary key) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`)
	require.NoError(t, err)
	n, err := transferTable(ctx, src, dst, name, "check")
	require.NoError(t, err)
	assert.Equal(t, 401, n)
	n, err = transferTable(ctx, src, dst, name, "copy")
	require.NoError(t, err)
	assert.Equal(t, 401, n)
	var ok int
	err = dst.QueryRow(`SELECT count(*) FROM test_cube_relay_copy WHERE id=2 AND fixed='partial' AND active AND deadline='2026-12-11 16:00:00.123456' AND quota=5000000000.25 AND note=''`).Scan(&ok)
	require.NoError(t, err)
	assert.Equal(t, 1, ok)
	_, err = dst.Exec("UPDATE test_cube_relay_copy SET note='' WHERE id=1")
	require.NoError(t, err)
	_, err = transferTable(ctx, src, dst, name, "verify")
	require.ErrorContains(t, err, "target row differs")

	_, err = src.Exec(`CREATE TABLE public.tasks (id bigint PRIMARY KEY, private_data json)`)
	require.NoError(t, err)
	_, err = src.Exec(`INSERT INTO public.tasks VALUES
		(1, '{"billing_context":{"tiered_snapshot":{"estimated_quota_before_group":123456.123456789012345678}}}'),
		(2, '{}'), (3, NULL), (4, '{"billing_context":{"tiered_snapshot":{"estimated_quota_before_group":null}}}')`)
	require.NoError(t, err)
	_, err = dst.Exec(`CREATE TEMPORARY TABLE tasks (id bigint PRIMARY KEY, private_data json) ENGINE=InnoDB`)
	require.NoError(t, err)
	for _, mode := range []string{"copy", "verify"} {
		n, err := transferTable(ctx, src, dst, "tasks", mode)
		require.NoError(t, err)
		assert.Equal(t, 4, n)
	}
}
