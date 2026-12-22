package data_ctrl

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"gin-biz-web-api/internal/tableboard"
	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/database"
	"github.com/gin-gonic/gin"
	mysqlDriver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestBoardConfigurationRequestBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name    string
		handler gin.HandlerFunc
	}{
		{"create", CreateTableBoard}, {"preview", PreviewTableBoard}, {"dimensions", TableBoardDimensionValues},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, size := range []int{8 << 20, 8<<20 + 1} {
				// Padding leaves the same well-formed JSON for both requests. An
				// empty configuration reaches semantic validation only within the limit.
				body := append([]byte("{}"), bytes.Repeat([]byte(" "), size-2)...)
				c, r := snapshotTestContext(t)
				c.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
				tc.handler(c)
				want := http.StatusUnprocessableEntity
				if size > 8<<20 {
					want = http.StatusBadRequest
				}
				if r.Code != want {
					t.Fatalf("%d bytes: HTTP %d, want %d", size, r.Code, want)
				}
			}
		})
	}
}

func TestMySQLTableBoardSavesMultiMiBLayout(t *testing.T) {
	dsn := os.Getenv("TABLE_BOARD_TEST_DSN")
	if dsn == "" {
		t.Skip("set TABLE_BOARD_TEST_DSN to an isolated test database")
	}
	cfg, err := mysqlDriver.ParseDSN(dsn)
	if err != nil || !strings.HasSuffix(cfg.DBName, "_test") {
		t.Fatal("dedicated test database required")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err = db.AutoMigrate(&model.TableBoard{}); err != nil {
		t.Fatal(err)
	}
	old := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = old })
	text := strings.Repeat("x", 1100)
	section := tableboard.Section{ID: "large", Title: "Large"}
	for range 80 {
		row := make([]tableboard.Cell, 25)
		for j := range row {
			row[j] = tableboard.Cell{Kind: "text", Text: text}
		}
		section.Cells = append(section.Cells, row)
	}
	layout := tableboard.Layout{Foreground: "#000000", Background: "#ffffff", Sources: []tableboard.Source{}, Sections: []tableboard.Section{section}}
	raw, err := json.Marshal(tableboard.Input{Name: "large", Layout: layout})
	if err != nil || len(raw) <= 2<<20 {
		t.Fatal("invalid large fixture", err)
	}
	c, r := snapshotTestContext(t)
	c.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(raw))
	CreateTableBoard(c)
	if r.Code != http.StatusCreated {
		t.Fatalf("save status %d", r.Code)
	}
	var reply struct{ Data struct{ ID uint } }
	if err = json.Unmarshal(r.Body.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	if reply.Data.ID == 0 {
		t.Fatal("no persistent board ID")
	}
	defer db.Delete(&model.TableBoard{}, reply.Data.ID)
	stored, err := boardStore(c).Get(t.Context(), reply.Data.ID)
	if err != nil {
		t.Fatal(err)
	}
	var reopened tableboard.Layout
	if err = json.Unmarshal([]byte(stored.Layout), &reopened); err != nil {
		t.Fatal(err)
	}
	if stored.Revision != 1 || reopened.Sections[0].Cells[79][24].Text != text {
		t.Fatal("saved layout truncated")
	}
}
