package node

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"knotera/internal/safenet"
)

const maxRows = 1000

func postgresDatabase() CredentialType {
	return CredentialType{
		Type: "postgres", Label: "PostgreSQL database", Description: "Runs queries in your database",
		Fields: []Field{
			{Name: "host", Label: "Server", Type: "text", Required: true, Help: "For example: db.example.com"},
			{Name: "port", Label: "Port", Type: "text", Default: "5432", Required: true},
			{Name: "database", Label: "Database", Type: "text", Required: true},
			{Name: "username", Label: "Username", Type: "text", Required: true, Help: "Use an account that can do only what your workflows need."},
			{Name: "password", Label: "Password", Type: "secret", Required: true},
			{Name: "security", Label: "Encryption", Type: "select", Options: []string{"Verified TLS", "TLS", "None"}, Required: true,
				Help: "TLS encrypts but does not check the server's certificate. Prefer Verified TLS."},
		},
		Check: func(v map[string]string) (string, string) {
			if port, err := strconv.ParseUint(v["port"], 10, 16); err != nil || port == 0 {
				return "port", "must be a number from 1 to 65535"
			}
			return "", ""
		},
	}
}

func postgres(dialer *net.Dialer) Type {
	return Type{
		Type: "postgres", Label: "PostgreSQL", Kind: "action", Outputs: []string{"main"},
		Icon:        "M4 6c0-4 16-4 16 0s-16 4-16 0v12c0 4 16 4 16 0V6M4 12c0 4 16 4 16 0",
		Description: "Runs a query in a database",
		Fields: []Field{
			{Name: "credential", Label: "Database", Type: "credential", Credentials: []string{"postgres"}, Required: true},
			{Name: "query", Label: "Query", Type: "textarea", Required: true,
				Help: "One SQL statement. Write $1, $2, and so on where values belong. It can return up to 1,000 rows."},
			{Name: "parameters", Label: "Values", Type: "json", Help: `A JSON list with the values for $1, $2, and so on, such as ["{{ trigger.body.email }}", 5].`},
		},
		Check: func(config map[string]any) (string, string) {
			// Data from outside must never become part of the SQL.
			if strings.Contains(Text(config["query"]), "{{") {
				return "query", "must not contain {{ }}; write $1 and put the value in Values"
			}
			return "", ""
		},
		Run: func(ctx context.Context, in Input) (Result, error) {
			output, err := runQuery(ctx, dialer, in)
			if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
				switch pgErr.Code[:min(2, len(pgErr.Code))] {
				case "08", "40", "53", "57": // connection, conflict, resources, shutdown
				default:
					err = Permanent(err)
				}
			} else if errors.Is(err, safenet.ErrBlocked) {
				err = Permanent(err)
			}
			if err != nil {
				return Result{}, err
			}
			return Result{Output: output}, nil
		},
	}
}

// runQuery uses a transaction, so a query that fails or returns too much
// changes nothing.
func runQuery(ctx context.Context, dialer *net.Dialer, in Input) (map[string]any, error) {
	args := []any{pgx.QueryResultFormats{pgx.TextFormatCode}}
	if value := in.Config["parameters"]; value != nil {
		list, ok := value.([]any)
		if !ok {
			return nil, Permanent(errors.New("values must be a JSON list"))
		}
		for _, item := range list {
			if item != nil {
				item = Text(item) // PostgreSQL converts text to the type it needs
			}
			args = append(args, item)
		}
	}

	config, err := databaseConfig(dialer, in.Credential.Values)
	if err != nil {
		return nil, Permanent(err)
	}
	conn, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		return nil, err
	}
	defer conn.Close(ctx) // also rolls back
	tx, err := conn.Begin(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, Text(in.Config["query"]), args...)
	if err != nil {
		return nil, err
	}
	columns := rows.FieldDescriptions()
	found, size := []any{}, 0
	for rows.Next() {
		row := make(map[string]any, len(columns))
		for i, raw := range rows.RawValues() {
			size += len(raw)
			row[columns[i].Name] = columnValue(columns[i].DataTypeOID, raw)
		}
		if found = append(found, row); len(found) > maxRows || size > MaxOutput {
			// Not rows.Close, which would first receive all the others.
			return nil, Permanent(fmt.Errorf("the result has more than %d rows or 1 MiB; add a LIMIT", maxRows))
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return map[string]any{"rows": found, "count": rows.CommandTag().RowsAffected()}, nil
}

func databaseConfig(dialer *net.Dialer, account map[string]string) (*pgx.ConnConfig, error) {
	// Set directly instead of in a connection string, where a value could add options.
	config, err := pgx.ParseConfig("host=unused sslmode=disable")
	if err != nil {
		return nil, err
	}
	port, err := strconv.ParseUint(account["port"], 10, 16)
	if err != nil {
		return nil, err
	}
	config.Host, config.Port, config.Database = account["host"], uint16(port), account["database"]
	config.User, config.Password = account["username"], account["password"]
	config.Fallbacks = nil
	config.DialFunc = dialer.DialContext
	// Works with connection poolers, and allows only one statement per query.
	config.DefaultQueryExecMode = pgx.QueryExecModeDescribeExec
	if account["security"] != "None" {
		config.TLSConfig = &tls.Config{ServerName: account["host"], InsecureSkipVerify: account["security"] == "TLS"}
	}
	return config, nil
}

// columnValue converts PostgreSQL's text format to a JSON value. Types without
// a JSON equivalent stay text.
func columnValue(oid uint32, raw []byte) any {
	if raw == nil {
		return nil
	}
	switch oid {
	case pgtype.BoolOID:
		return string(raw) == "t"
	case pgtype.Int8OID, pgtype.NumericOID:
		if len(raw) > 15 { // a JSON number is exact only up to 15 digits
			return string(raw)
		}
		fallthrough
	case pgtype.Int2OID, pgtype.Int4OID, pgtype.Float4OID, pgtype.Float8OID, pgtype.JSONOID, pgtype.JSONBOID:
		var value any
		if json.Unmarshal(raw, &value) == nil { // fails for NaN and Infinity
			return value
		}
	}
	return string(raw)
}
