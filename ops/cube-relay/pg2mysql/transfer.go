package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
)

// Compare a multiset of row hashes. PostgreSQL and MySQL do not necessarily
// order a composite text key alike. Only hashes and a bounded batch stay in RAM.
func transferTable(ctx context.Context, src, dst *sql.Tx, name, mode string) (int, error) {
	rows, err := src.QueryContext(ctx, `SELECT * FROM public."`+name+`"`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return 0, err
	}
	types, err := rows.ColumnTypes()
	if err != nil {
		return 0, err
	}
	info, err := dst.QueryContext(ctx, "SELECT * FROM `"+name+"` LIMIT 0")
	if err != nil {
		return 0, err
	}
	targetCols, err := info.Columns()
	info.Close()
	if err != nil {
		return 0, err
	}
	sorted := slices.Clone(cols)
	slices.Sort(sorted)
	slices.Sort(targetCols)
	if !slices.Equal(sorted, targetCols) {
		return 0, validationError("column set mismatch")
	}
	// All identifiers come from the verified schema; bind every data value.
	fields := "`" + strings.Join(cols, "`,`") + "`"
	insert := "INSERT INTO `" + name + "` (" + fields + ") VALUES "
	group := "(" + strings.Repeat("?,", len(cols)-1) + "?)"
	var args []any
	size := 0
	flush := func() error {
		if len(args) == 0 {
			return nil
		}
		groups := len(args) / len(cols)
		_, err := dst.ExecContext(ctx, insert+strings.Repeat(group+",", groups-1)+group, args...)
		args = args[:0]
		size = 0
		return err
	}

	hashes := make(map[[32]byte]int)
	count := 0
	for rows.Next() {
		values, digest, n, err := readRow(rows, types)
		if err != nil {
			return 0, err
		}
		count++
		if mode == "check" {
			continue
		}
		hashes[digest]++
		if mode == "copy" {
			if size+n > 2<<20 || len(args) >= len(cols)*200 {
				if err := flush(); err != nil {
					return 0, err
				}
			}
			args = append(args, values...)
			size += n
		}
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if mode == "check" {
		return count, nil
	}
	if err := flush(); err != nil {
		return 0, err
	}
	if name == "tasks" && mode == "copy" {
		if err := restoreTaskEstimates(ctx, src, dst); err != nil {
			return 0, err
		}
	}
	// The same transaction sees the converted values before COMMIT.
	check, err := dst.QueryContext(ctx, "SELECT "+fields+" FROM `"+name+"`")
	if err != nil {
		return 0, err
	}
	defer check.Close()
	for check.Next() {
		_, digest, _, err := readRow(check, types)
		if err != nil {
			return 0, err
		}
		if hashes[digest] == 0 {
			return 0, validationError("target row differs from source")
		}
		hashes[digest]--
		if hashes[digest] == 0 {
			delete(hashes, digest)
		}
	}
	if err := check.Err(); err != nil {
		return 0, err
	}
	if len(hashes) != 0 {
		return 0, validationError("missing rows")
	}
	return count, nil
}

// MySQL parses JSON fractions as DOUBLE. Bind the original PostgreSQL text as
// DECIMAL so the pre-group quota survives the exact row comparison below.
func restoreTaskEstimates(ctx context.Context, src, dst *sql.Tx) error {
	rows, err := src.QueryContext(ctx, `
		SELECT id, estimate::text FROM (
			SELECT id, private_data #> '{billing_context,tiered_snapshot,estimated_quota_before_group}' AS estimate
			FROM public.tasks
		) AS snapshots WHERE json_typeof(estimate) = 'number'`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var estimate string
		if err := rows.Scan(&id, &estimate); err != nil {
			return err
		}
		if !strings.ContainsAny(estimate, ".eE") {
			continue
		}
		_, err := dst.ExecContext(ctx, `UPDATE tasks SET private_data = JSON_REPLACE(
			private_data, '$.billing_context.tiered_snapshot.estimated_quota_before_group',
			CAST(? AS DECIMAL(65,30))) WHERE id = ?`, estimate, id)
		if err != nil {
			return err
		}
	}
	return rows.Err()
}

func readRow(rows *sql.Rows, types []*sql.ColumnType) ([]any, [32]byte, int, error) {
	values := make([]any, len(types))
	ptrs := make([]any, len(types))
	for i := range values {
		ptrs[i] = &values[i]
	}
	var digest [32]byte
	if err := rows.Scan(ptrs...); err != nil {
		return nil, digest, 0, err
	}
	var buf []byte
	for i, v := range values {
		if v == nil {
			buf = binary.BigEndian.AppendUint64(buf, 0)
			continue
		}
		var s string
		switch x := v.(type) {
		case []byte:
			s = string(x)
			values[i] = s // JSON and UTF-8 text must not be bound as binary strings.
		case time.Time:
			values[i] = x.UTC()
			s = x.UTC().Format(time.RFC3339Nano)
		case bool:
			s = "0"
			if x {
				s = "1"
			}
		default:
			s = fmt.Sprint(x)
		}
		switch types[i].DatabaseTypeName() {
		case "BPCHAR":
			// PostgreSQL pads CHAR values with spaces; MySQL strips this
			// padding on read. VARCHAR and TEXT remain byte-exact.
			s = strings.TrimRight(s, " ")
		case "JSON", "JSONB":
			b, err := canonicalJSON([]byte(s))
			if err != nil {
				return nil, digest, 0, err
			}
			s = string(b)
		case "NUMERIC":
			n, ok := new(big.Rat).SetString(s)
			if !ok {
				return nil, digest, 0, validationError("invalid numeric")
			}
			s = n.RatString()
		}
		// 0 represents NULL, 1 represents the empty string.
		buf = binary.BigEndian.AppendUint64(buf, uint64(len(s))+1)
		buf = append(buf, s...)
	}
	return values, sha256.Sum256(buf), len(buf), nil
}

// MySQL reorders object keys and rewrites whitespace. Keep exact numeric
// values (including IDs larger than 2^53) instead of decoding via float64.
func canonicalJSON(data []byte) (common.RawMessage, error) {
	data = bytes.TrimSpace(data)
	if len(data) == 0 {
		return nil, validationError("empty JSON")
	}
	switch data[0] {
	case '{':
		var items map[string]common.RawMessage
		if err := common.Unmarshal(data, &items); err != nil {
			return nil, err
		}
		for k, v := range items {
			item, err := canonicalJSON(v)
			if err != nil {
				return nil, err
			}
			items[k] = item
		}
		return common.Marshal(items)
	case '[':
		var items []common.RawMessage
		if err := common.Unmarshal(data, &items); err != nil {
			return nil, err
		}
		for i, v := range items {
			item, err := canonicalJSON(v)
			if err != nil {
				return nil, err
			}
			items[i] = item
		}
		return common.Marshal(items)
	case '"':
		var value string
		if err := common.Unmarshal(data, &value); err != nil {
			return nil, err
		}
		return common.Marshal(value)
	case 't', 'f', 'n':
		return data, nil
	default:
		n, err := decimal.NewFromString(string(data))
		if err != nil {
			return nil, err
		}
		return []byte(n.String()), nil
	}
}
