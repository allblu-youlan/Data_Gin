package qimaisync

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"gin-biz-web-api/config"
	"gin-biz-web-api/pkg/database"

	_ "github.com/microsoft/go-mssqldb"
	"github.com/microsoft/go-mssqldb/msdsn"
)

type SQLServerSource struct {
	db *sql.DB
}

func OpenSQLServerSource(ctx context.Context, cfg config.QimaiSQLServerConfig) (*SQLServerSource, error) {
	connectionURL, err := sqlServerConnectionURL(cfg)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlserver", connectionURL)
	if err != nil {
		return nil, qimaiSourceFailure(ctx, "open qimai SQL Server connection", err)
	}
	db.SetMaxOpenConns(2)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(30 * time.Minute)
	db.SetConnMaxIdleTime(5 * time.Minute)
	connectTimeout := cfg.ConnectTimeout
	if connectTimeout <= 0 {
		connectTimeout = 10 * time.Second
	}
	pingCtx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		_ = db.Close()
		cause := errors.Join(err, pingCtx.Err())
		return nil, qimaiSourceError{message: "connect to qimai SQL Server: " + sqlServerConnectionClass(cause), cause: cause}
	}
	return &SQLServerSource{db: db}, nil
}

func sqlServerConnectionClass(err error) string {
	var serverError interface {
		SQLErrorNumber() int32
		SQLErrorState() uint8
	}
	if errors.As(err, &serverError) {
		return fmt.Sprintf("sqlserver_%d_state_%d", serverError.SQLErrorNumber(), serverError.SQLErrorState())
	}
	var dnsError *net.DNSError
	if errors.As(err, &dnsError) {
		return "dns_error"
	}
	// go-mssqldb v1.9.4 formats TDS 7.x handshake errors as text, losing
	// the x509 error type. Only return fixed categories from those messages.
	detail := err.Error()
	switch {
	case errors.Is(err, syscall.EHOSTUNREACH), errors.Is(err, syscall.ENETUNREACH):
		return "network_unreachable"
	case strings.HasPrefix(detail, "failed to setup TLS: cannot read certificate "):
		return "cannot read QIMAI_SYNC_SQLSERVER_CA_FILE"
	case strings.HasPrefix(detail, "TLS Handshake failed:"):
		switch {
		case strings.Contains(detail, "x509: certificate signed by unknown authority"):
			return "tls_certificate_untrusted"
		case strings.Contains(detail, "x509: certificate is valid for"):
			return "tls_certificate_name_mismatch"
		case strings.Contains(detail, "x509:"):
			return "tls_certificate_invalid"
		default:
			return "tls_handshake_failed"
		}
	case detail == "server does not support encryption", detail == "encrypt negotiation failed":
		return "tls_encryption_unsupported"
	default:
		return database.FailureClass(err)
	}
}

func sqlServerConnectionURL(cfg config.QimaiSQLServerConfig) (string, error) {
	host := strings.TrimSpace(cfg.Host)
	if host == "" || strings.ContainsAny(host, "/\\?#@ \t\r\n") || cfg.Port < 1 || cfg.Port > 65535 || strings.TrimSpace(cfg.Database) == "" || strings.TrimSpace(cfg.Username) == "" || strings.TrimSpace(cfg.Password) == "" {
		return "", fmt.Errorf("invalid qimai SQL Server connection settings")
	}
	connectTimeout := cfg.ConnectTimeout
	if connectTimeout <= 0 {
		connectTimeout = 10 * time.Second
	}
	parameters := url.Values{
		"database":               {cfg.Database},
		"encrypt":                {"true"},
		"TrustServerCertificate": {strconv.FormatBool(cfg.TrustServerCertificate)},
		"connection timeout":     {strconv.FormatInt(int64((connectTimeout+time.Second-1)/time.Second), 10)},
		"app name":               {"Data_Gin qimai sync"},
	}
	if cfg.HostInCertificate != "" {
		parameters.Set(msdsn.HostNameInCertificate, cfg.HostInCertificate)
	}
	if cfg.CAFile != "" {
		parameters.Set(msdsn.Certificate, cfg.CAFile)
	}
	connection := url.URL{
		Scheme:   "sqlserver",
		User:     url.UserPassword(cfg.Username, cfg.Password),
		Host:     net.JoinHostPort(host, strconv.Itoa(cfg.Port)),
		RawQuery: parameters.Encode(),
	}
	return connection.String(), nil
}

// Read streams a complete source table and passes converted rows to consume.
// Its count includes only batches successfully accepted by the consumer.
func (source *SQLServerSource) Read(ctx context.Context, table Table, batchSize int, consume func([][]any) error) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if source == nil || source.db == nil || batchSize < 1 || consume == nil {
		return 0, fmt.Errorf("invalid qimai SQL Server read configuration")
	}
	var allowed bool
	for _, candidate := range Tables() {
		if candidate.Source == table.Source {
			table, allowed = candidate, true
			break
		}
	}
	if !allowed {
		return 0, fmt.Errorf("unsupported qimai SQL Server source table")
	}
	columns, err := source.readSourceColumns(ctx, table)
	if err != nil {
		return 0, err
	}
	statement := "SELECT " + strings.Join(columns, ", ") + " FROM [dbo].[" + table.Source + "]"
	rows, err := source.db.QueryContext(ctx, statement)
	if err != nil {
		return 0, qimaiSourceFailure(ctx, "query qimai SQL Server table "+table.Target, err)
	}
	defer rows.Close()
	batch := make([][]any, 0, batchSize)
	var count int64
	flush := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := consume(batch); err != nil {
			return qimaiSourceFailure(ctx, "consume qimai table "+table.Target, err)
		}
		count += int64(len(batch))
		batch = make([][]any, 0, batchSize)
		return nil
	}
	for rows.Next() {
		values := make([]any, len(table.Columns))
		destinations := make([]any, len(values))
		for index := range values {
			destinations[index] = &values[index]
		}
		if err := rows.Scan(destinations...); err != nil {
			return count, qimaiSourceFailure(ctx, "scan qimai SQL Server table "+table.Target, err)
		}
		normalized, err := NormalizeRow(table, values)
		if err != nil {
			return count, err
		}
		batch = append(batch, normalized)
		if len(batch) == batchSize {
			if err := flush(); err != nil {
				return count, err
			}
		}
	}
	if err := rows.Err(); err != nil {
		return count, qimaiSourceFailure(ctx, "iterate qimai SQL Server table "+table.Target, err)
	}
	if len(batch) > 0 {
		if err := flush(); err != nil {
			return count, err
		}
	}
	return count, nil
}

func (source *SQLServerSource) readSourceColumns(ctx context.Context, table Table) ([]string, error) {
	rows, err := source.db.QueryContext(ctx, `SELECT [name] FROM sys.columns
WHERE [object_id] = OBJECT_ID(N'dbo.' + @p1)
ORDER BY [column_id]`, table.Source)
	if err != nil {
		return nil, qimaiSourceFailure(ctx, "read qimai SQL Server metadata", err)
	}
	defer rows.Close()
	actual := make(map[string][]string)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, qimaiSourceFailure(ctx, "scan qimai SQL Server metadata", err)
		}
		key := normalizeSourceColumn(name)
		actual[key] = append(actual[key], name)
	}
	if err := rows.Err(); err != nil {
		return nil, qimaiSourceFailure(ctx, "iterate qimai SQL Server metadata", err)
	}
	columns := make([]string, len(table.Columns))
	for index, column := range table.Columns {
		names := actual[normalizeSourceColumn(column.Source)]
		if len(names) != 1 {
			return nil, fmt.Errorf("qimai SQL Server column mapping is missing or ambiguous for %s.%s", table.Target, column.Target)
		}
		columns[index] = "[" + strings.ReplaceAll(names[0], "]", "]]") + "]"
	}
	return columns, nil
}

func normalizeSourceColumn(name string) string {
	return strings.Map(func(character rune) rune {
		if unicode.IsSpace(character) {
			return -1
		}
		switch character {
		case '（':
			return '('
		case '）':
			return ')'
		default:
			return character
		}
	}, name)
}

func (source *SQLServerSource) Close() error {
	if source == nil || source.db == nil {
		return nil
	}
	return source.db.Close()
}

// Keep the cause inspectable with errors.Is without printing driver messages,
// which can include connection strings, SQL literals, or customer data.
type qimaiSourceError struct {
	message string
	cause   error
}

func (err qimaiSourceError) Error() string { return err.message }
func (err qimaiSourceError) Unwrap() error { return err.cause }

func qimaiSourceFailure(ctx context.Context, message string, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return qimaiSourceError{message: message, cause: err}
}
