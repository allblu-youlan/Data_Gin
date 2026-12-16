package qimaisync

import (
	"context"
	"crypto/x509"
	"database/sql"
	"database/sql/driver"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"gin-biz-web-api/config"
	"github.com/godror/godror"
	mssql "github.com/microsoft/go-mssqldb"
	"github.com/microsoft/go-mssqldb/msdsn"
)

func TestSQLServerConnectionURLEscapesCredentialsAndVerifiesTLS(t *testing.T) {
	connectionURL, err := sqlServerConnectionURL(config.QimaiSQLServerConfig{
		Host: "sql.example.test", Port: 1433, Database: "orders & returns", Username: "reader@example", Password: "p@ss:/?# word", ConnectTimeout: 8 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(connectionURL)
	if err != nil {
		t.Fatal(err)
	}
	password, _ := parsed.User.Password()
	if password != "p@ss:/?# word" || parsed.User.Username() != "reader@example" || parsed.Query().Get("database") != "orders & returns" {
		t.Fatal("connection URL did not preserve escaped credentials and database")
	}
	if parsed.Scheme != "sqlserver" || parsed.Query().Get("encrypt") != "true" || parsed.Query().Get("TrustServerCertificate") != "false" {
		t.Fatal("connection URL does not require encrypted, verified TLS")
	}
}

func TestOpenSQLServerSourceIdentifiesConnectDeadline(t *testing.T) {
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	_, err := OpenSQLServerSource(ctx, config.QimaiSQLServerConfig{
		Host: "localhost", Port: 1433, Database: "private-db", Username: "private-user", Password: "private-password",
	})
	if !errors.Is(err, context.DeadlineExceeded) || err.Error() != "connect to qimai SQL Server: deadline_exceeded" {
		t.Fatalf("unexpected connect diagnostic: %v", err)
	}
}

func TestSQLServerExplicitTrustStillRequiresEncryption(t *testing.T) {
	dsn, err := sqlServerConnectionURL(config.QimaiSQLServerConfig{
		Host: "route.example", Port: 1433, Database: "test", Username: "reader", Password: "test",
		TrustServerCertificate: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := msdsn.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Encryption != msdsn.EncryptionRequired || !cfg.TLSConfig.InsecureSkipVerify {
		t.Fatal("explicit trust must still require encryption")
	}
}

func TestSQLServerDriverVerifiesConfiguredNameAndCA(t *testing.T) {
	server := httptest.NewTLSServer(nil)
	defer server.Close()
	cert := server.Certificate()
	name := cert.DNSNames[0]
	caFile := filepath.Join(t.TempDir(), "rds ca.pem")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	dsn, err := sqlServerConnectionURL(config.QimaiSQLServerConfig{
		Host: "route.example", Port: 1433, Database: "test", Username: "reader", Password: "test",
		HostInCertificate: name, CAFile: caFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := msdsn.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Host != "route.example" || cfg.Encryption != msdsn.EncryptionRequired || cfg.TLSConfig.InsecureSkipVerify || cfg.TLSConfig.ServerName != name {
		t.Fatal("unexpected routing address or TLS configuration")
	}
	if _, err := cert.Verify(x509.VerifyOptions{Roots: cfg.TLSConfig.RootCAs, DNSName: name}); err != nil {
		t.Fatal(err)
	}
}

func TestSQLServerConnectionClassRedactsDriverDetails(t *testing.T) {
	for _, test := range []struct {
		cause error
		want  string
	}{
		{&net.DNSError{Name: "private-host"}, "dns_error"},
		{fmt.Errorf("unable to open tcp connection with host 'private-host': %w", syscall.ECONNREFUSED), "connection_refused"},
		{fmt.Errorf("dial tcp private-host: %w", syscall.EHOSTUNREACH), "network_unreachable"},
		{syscall.ENETUNREACH, "network_unreachable"},
		{errors.New("TLS Handshake failed: tls: failed to verify certificate: x509: certificate signed by unknown authority"), "tls_certificate_untrusted"},
		{errors.New("TLS Handshake failed: tls: failed to verify certificate: x509: certificate is valid for private-host, not the requested name"), "tls_certificate_name_mismatch"},
		{errors.New("TLS Handshake failed: tls: failed to verify certificate: x509: certificate has expired"), "tls_certificate_invalid"},
		{errors.New("TLS Handshake failed: private-detail"), "tls_handshake_failed"},
		{errors.New("server does not support encryption"), "tls_encryption_unsupported"},
		{mssql.Error{Number: 18456, State: 1, Message: "login failed for private-user"}, "sqlserver_18456_state_1"},
		{mssql.Error{Number: 4060, Message: "cannot open private-db"}, "sqlserver_4060_state_0"},
		{errors.New("private-connection-string"), "operation_failed"},
	} {
		if got := sqlServerConnectionClass(test.cause); got != test.want {
			t.Errorf("connection class = %q, want %q", got, test.want)
		}
	}
}

func TestSQLServerSourceReportsMissingCAFile(t *testing.T) {
	_, err := OpenSQLServerSource(t.Context(), config.QimaiSQLServerConfig{
		Host: "route.example", Port: 1433, Database: "test", Username: "reader", Password: "test",
		CAFile: filepath.Join(t.TempDir(), "private-path.pem"),
	})
	if err == nil || err.Error() != "connect to qimai SQL Server: cannot read QIMAI_SYNC_SQLSERVER_CA_FILE" {
		t.Fatalf("unexpected missing CA diagnostic: %v", err)
	}
}

func TestSQLServerReadResolvesMetadataAndStreamsNormalizedBatches(t *testing.T) {
	fixture := newQimaiSourceFixture(t, 5)
	fixture.metadata[11] = "订单应付 ( 分 )"
	source := &SQLServerSource{db: sql.OpenDB(fixture)}
	t.Cleanup(func() { _ = source.Close() })
	var batches []int
	var firstAmount any
	count, err := source.Read(t.Context(), Tables()[0], 2, func(rows [][]any) error {
		batches = append(batches, len(rows))
		if firstAmount == nil {
			firstAmount = rows[0][11]
		}
		return nil
	})
	if err != nil || count != 5 {
		t.Fatalf("Read count=%d, error=%v", count, err)
	}
	if len(batches) != 3 || batches[0] != 2 || batches[1] != 2 || batches[2] != 1 || firstAmount != godror.Number("100") {
		t.Fatalf("unexpected batches %v or amount %v", batches, firstAmount)
	}
	if !strings.Contains(fixture.query, "[订单应付 ( 分 )]") || !strings.Contains(fixture.query, "[dbo].[qimai_01_sales_order]") || strings.Contains(strings.ToUpper(fixture.query), "NOLOCK") || strings.Contains(fixture.query, "SELECT *") {
		t.Fatalf("unsafe or incorrect source query: %s", fixture.query)
	}
	if !fixture.rowsClosed {
		t.Fatal("source rows were not closed")
	}
}

func TestSQLServerReadStopsAfterConsumerFailure(t *testing.T) {
	fixture := newQimaiSourceFixture(t, 5)
	source := &SQLServerSource{db: sql.OpenDB(fixture)}
	t.Cleanup(func() { _ = source.Close() })
	calls := 0
	consumerErr := errors.New("private-consumer-value")
	count, err := source.Read(t.Context(), Tables()[0], 2, func([][]any) error {
		calls++
		return consumerErr
	})
	if err == nil || count != 0 || calls != 1 || !fixture.rowsClosed {
		t.Fatalf("failed consumer did not stop and close read: count=%d calls=%d closed=%v", count, calls, fixture.rowsClosed)
	}
	if !errors.Is(err, consumerErr) || strings.Contains(err.Error(), "private-consumer-value") {
		t.Fatal("consumer error identity was lost or its value was exposed")
	}
}

func TestSQLServerReadRejectsMissingOrAmbiguousMetadata(t *testing.T) {
	for _, test := range []struct {
		name   string
		mutate func(*qimaiSourceFixture)
	}{
		{"missing", func(f *qimaiSourceFixture) { f.metadata = f.metadata[1:] }},
		{"ambiguous", func(f *qimaiSourceFixture) { f.metadata = append(f.metadata, "订单应付 (分)") }},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newQimaiSourceFixture(t, 1)
			test.mutate(fixture)
			source := &SQLServerSource{db: sql.OpenDB(fixture)}
			t.Cleanup(func() { _ = source.Close() })
			_, err := source.Read(t.Context(), Tables()[0], 2, func([][]any) error { t.Fatal("invalid source schema was consumed"); return nil })
			if err == nil || fixture.query != "" {
				t.Fatal("source schema mismatch did not fail before selecting data")
			}
		})
	}
}

func TestSQLServerReadSurfacesRowsFailureAndContextCancellation(t *testing.T) {
	fixture := newQimaiSourceFixture(t, 1)
	fixture.rowErr = errors.New("private-driver-value")
	source := &SQLServerSource{db: sql.OpenDB(fixture)}
	t.Cleanup(func() { _ = source.Close() })
	_, err := source.Read(t.Context(), Tables()[0], 2, func([][]any) error { return nil })
	if err == nil || strings.Contains(err.Error(), "private-driver-value") || !fixture.rowsClosed {
		t.Fatal("source row failure was ignored, exposed, or leaked rows")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = source.Read(ctx, Tables()[0], 2, func([][]any) error { return nil })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("context cancellation was not preserved: %v", err)
	}
}

func TestSQLServerReadRejectsUnknownTable(t *testing.T) {
	fixture := newQimaiSourceFixture(t, 1)
	source := &SQLServerSource{db: sql.OpenDB(fixture)}
	t.Cleanup(func() { _ = source.Close() })
	_, err := source.Read(t.Context(), Table{Source: "orders; DROP TABLE users"}, 2, func([][]any) error { return nil })
	if err == nil || fixture.query != "" || fixture.metadataRead {
		t.Fatal("non-allowlisted table reached SQL Server")
	}
}

type qimaiSourceFixture struct {
	metadata                 []string
	values                   [][]driver.Value
	query                    string
	metadataRead, rowsClosed bool
	rowErr                   error
}

func newQimaiSourceFixture(t *testing.T, rowCount int) *qimaiSourceFixture {
	t.Helper()
	fixture := &qimaiSourceFixture{}
	for _, column := range Tables()[0].Columns {
		fixture.metadata = append(fixture.metadata, column.Source)
	}
	for range rowCount {
		values := make([]driver.Value, 23)
		values[0], values[1], values[11] = "order-1", "store-1", "100"
		fixture.values = append(fixture.values, values)
	}
	return fixture
}

func (fixture *qimaiSourceFixture) Connect(context.Context) (driver.Conn, error) {
	return &qimaiSourceConnection{fixture}, nil
}
func (*qimaiSourceFixture) Driver() driver.Driver { return qimaiSourceDriver{} }

type qimaiSourceDriver struct{}

func (qimaiSourceDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("connector required")
}

type qimaiSourceConnection struct{ fixture *qimaiSourceFixture }

func (*qimaiSourceConnection) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("unexpected prepare")
}
func (*qimaiSourceConnection) Close() error { return nil }
func (*qimaiSourceConnection) Begin() (driver.Tx, error) {
	return nil, errors.New("unexpected transaction")
}
func (connection *qimaiSourceConnection) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	fixture := connection.fixture
	if strings.Contains(query, "sys.columns") {
		if len(args) != 1 || args[0].Value != "qimai_01_sales_order" {
			return nil, errors.New("missing parameterized metadata table")
		}
		fixture.metadataRead = true
		rows := make([][]driver.Value, len(fixture.metadata))
		for index, column := range fixture.metadata {
			rows[index] = []driver.Value{column}
		}
		return &qimaiSourceRows{columns: []string{"name"}, values: rows}, nil
	}
	fixture.query = query
	return &qimaiSourceRows{columns: fixture.metadata[:23], values: fixture.values, fixture: fixture}, nil
}

type qimaiSourceRows struct {
	columns []string
	values  [][]driver.Value
	index   int
	fixture *qimaiSourceFixture
}

func (rows *qimaiSourceRows) Columns() []string { return rows.columns }
func (rows *qimaiSourceRows) Close() error {
	if rows.fixture != nil {
		rows.fixture.rowsClosed = true
	}
	return nil
}
func (rows *qimaiSourceRows) Next(values []driver.Value) error {
	if rows.index == len(rows.values) {
		if rows.fixture != nil && rows.fixture.rowErr != nil {
			return rows.fixture.rowErr
		}
		return io.EOF
	}
	copy(values, rows.values[rows.index])
	rows.index++
	return nil
}
