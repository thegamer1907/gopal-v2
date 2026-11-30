package seed

import (
	"bufio"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Dump writes the whole database (schema, schema_migrations, rows) as SQL text that
// recreates it: the release snapshots in internal/db/testdata/upgrade are made this
// way, so the upgrade test can migrate an old version's database. Rows are written in
// rowid order and floats in shortest form, so the same database always dumps the same.
func Dump(conn *sql.DB, w io.Writer) error {
	bw := bufio.NewWriter(w)
	fmt.Fprintln(bw, "-- gopal-v2 database snapshot (fake seed data). Recreate with: sqlite3 x.db < this-file")
	fmt.Fprintln(bw, "PRAGMA foreign_keys=OFF;")
	fmt.Fprintln(bw, "BEGIN TRANSACTION;")

	type obj struct{ typ, name, sql string }
	rows, err := conn.Query(`SELECT type, name, sql FROM sqlite_master
		WHERE sql IS NOT NULL AND name NOT LIKE 'sqlite_%' ORDER BY CASE type WHEN 'table' THEN 0 ELSE 1 END, name`)
	if err != nil {
		return err
	}
	var objs []obj
	for rows.Next() {
		var o obj
		if err := rows.Scan(&o.typ, &o.name, &o.sql); err != nil {
			rows.Close()
			return err
		}
		objs = append(objs, o)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, o := range objs {
		fmt.Fprintf(bw, "%s;\n", o.sql)
		if o.typ != "table" {
			continue
		}
		if err := dumpRows(conn, bw, o.name); err != nil {
			return fmt.Errorf("dump %s: %w", o.name, err)
		}
	}
	fmt.Fprintln(bw, "COMMIT;")
	return bw.Flush()
}

func dumpRows(conn *sql.DB, w io.Writer, table string) error {
	q := `"` + strings.ReplaceAll(table, `"`, `""`) + `"`
	rows, err := conn.Query(`SELECT * FROM ` + q + ` ORDER BY rowid`)
	if err != nil {
		return err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return err
	}
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return err
		}
		lits := make([]string, len(vals))
		for i, v := range vals {
			lits[i] = literal(v)
		}
		fmt.Fprintf(w, "INSERT INTO %s VALUES(%s);\n", q, strings.Join(lits, ","))
	}
	return rows.Err()
}

func literal(v any) string {
	switch x := v.(type) {
	case nil:
		return "NULL"
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		s := strconv.FormatFloat(x, 'g', -1, 64)
		if !strings.ContainsAny(s, ".eEnN") {
			s += ".0" // keep REAL columns REAL
		}
		return s
	case bool:
		if x {
			return "1"
		}
		return "0"
	case []byte:
		return "X'" + hex.EncodeToString(x) + "'"
	case string:
		return "'" + strings.ReplaceAll(x, "'", "''") + "'"
	default:
		return "'" + strings.ReplaceAll(fmt.Sprint(x), "'", "''") + "'"
	}
}
