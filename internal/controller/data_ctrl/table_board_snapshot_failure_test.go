package data_ctrl

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"

	"gin-biz-web-api/constant"
	"gin-biz-web-api/internal/service/data_svc"
	"gin-biz-web-api/internal/tableboard"
	"gin-biz-web-api/pkg/database"
	"gin-biz-web-api/pkg/logger"

	"github.com/gin-gonic/gin"
	"github.com/xuri/excelize/v2"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func snapshotTestContext(t *testing.T) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(r)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/table-boards/2/evaluate", nil)
	c.Params = gin.Params{{Key: "id", Value: "2"}}
	c.Set(constant.CurrentUserID, uint(3))
	return c, r
}

func TestBoardCalculationRetainsResultsWhenSnapshotUnavailable(t *testing.T) {
	core, logs := observer.New(zap.WarnLevel)
	old := logger.Logger
	logger.Logger = zap.New(core)
	t.Cleanup(func() { logger.Logger = old })
	networkErr := &net.OpError{Op: "write", Net: "tcp", Err: os.ErrDeadlineExceeded}
	cacheErr := errors.Join(data_svc.ErrBoardSnapshotUnavailable, networkErr)
	for _, tc := range []struct {
		name        string
		err         error
		cancel      bool
		status      int
		unavailable bool
	}{
		{"saved", nil, false, http.StatusOK, false},
		{"cache timeout keeps results", cacheErr, false, http.StatusOK, true},
		{"cancelled request cannot degrade", cacheErr, true, http.StatusServiceUnavailable, false},
		{"serialization failure cannot degrade", errors.New("invalid snapshot payload"), false, http.StatusServiceUnavailable, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, r := snapshotTestContext(t)
			if tc.cancel {
				ctx, cancel := context.WithCancel(c.Request.Context())
				cancel()
				c.Request = c.Request.WithContext(ctx)
			}
			value := "123"
			calculation := data_svc.BoardCalculation{Revision: 7, CalculationID: "saved-id", Cells: []data_svc.BoardCellResult{{SectionID: "sales", Address: "A1", Status: "ok", Value: &value}}}
			writeBoardCalculationResponse(c, calculation, tc.err)
			if r.Code != tc.status {
				t.Fatalf("status=%d body=%s", r.Code, r.Body)
			}
			if tc.status == http.StatusOK {
				var reply struct {
					Data data_svc.BoardCalculation `json:"data"`
				}
				if err := json.Unmarshal(r.Body.Bytes(), &reply); err != nil {
					t.Fatal(err)
				}
				got := reply.Data
				if got.ExportUnavailable != tc.unavailable || got.Revision != 7 || len(got.Cells) != 1 || *got.Cells[0].Value != "123" {
					t.Fatalf("lost calculation: %+v", got)
				}
				if (got.CalculationID == "") != tc.unavailable {
					t.Fatalf("invalid export handle: %+v", got)
				}
			}
			if r.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("private results must not be cached")
			}
			if strings.Contains(r.Body.String(), "write tcp") {
				t.Fatal("internal transport error leaked")
			}
		})
	}
	if logs.FilterMessage("看板计算完成，但导出快照保存失败").Len() != 1 {
		t.Fatal("snapshot degradation must be observable once")
	}
}

func TestBoardSnapshotFailureDoesNotOpenMySQLAvailabilityGate(t *testing.T) {
	if !database.CanServe(t.Context()) {
		t.Fatal("database gate unexpectedly open before test")
	}
	c, r := snapshotTestContext(t)
	err := errors.Join(data_svc.ErrBoardSnapshotUnavailable, &net.OpError{Op: "write", Net: "tcp", Err: os.ErrDeadlineExceeded})
	boardResponse(c, http.StatusOK, nil, err)
	if r.Code != http.StatusServiceUnavailable || !database.CanServe(t.Context()) {
		t.Fatal("Redis failure opened MySQL circuit or was reported as expired")
	}
	if len(c.Errors) != 1 || !errors.Is(c.Errors[0].Err, err) {
		t.Fatal("lost diagnostic cause")
	}
}

func TestBoardExportSnapshotRetainsGridAndResponseCells(t *testing.T) {
	value := "1234.50"
	layout := tableboard.Layout{Foreground: "#000000", Background: "#ffffff", Sections: []tableboard.Section{{ID: "sales", Title: "Sales", Cells: [][]tableboard.Cell{{{Kind: "expression", Expression: "=1000+234.5", Format: "money_2"}}}}}}
	calculation := data_svc.BoardCalculation{CalculationID: "saved-id", Revision: 15, Cells: []data_svc.BoardCellResult{{SectionID: "sales", Address: "A1", Status: "ok", Value: &value}}}
	export, err := data_svc.BuildBoardSnapshot(layout, calculation.Cells)
	if err != nil {
		t.Fatal(err)
	}
	calculation.Export = export
	snapshot := exportSnapshot(calculation)
	if snapshot.Cells != nil || snapshot.CalculationID != calculation.CalculationID || snapshot.Revision != 15 || !reflect.DeepEqual(snapshot.Export, export) {
		t.Fatalf("invalid export-only snapshot: %+v", snapshot)
	}
	c, r := snapshotTestContext(t)
	writeBoardCalculationResponse(c, calculation, nil)
	var body struct{ Data data_svc.BoardCalculation }
	if err = json.Unmarshal(r.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Data.Cells) != 1 || body.Data.Cells[0].Display != "1,234.50" || *body.Data.Cells[0].Value != value || body.Data.CalculationID != snapshot.CalculationID {
		t.Fatalf("lost screen result: %+v", body.Data)
	}
	csv, err := data_svc.RenderBoardCSV(snapshot.Export)
	if err != nil || !strings.Contains(string(csv), body.Data.Cells[0].Display) {
		t.Fatalf("CSV = %q, err=%v", csv, err)
	}
	xlsx, err := data_svc.RenderBoardXLSX(snapshot.Export)
	if err != nil {
		t.Fatal(err)
	}
	book, err := excelize.OpenReader(bytes.NewReader(xlsx))
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	if got, err := book.GetCellValue(book.GetSheetName(0), "A1"); err != nil || got != body.Data.Cells[0].Display {
		t.Fatalf("Excel cell %q, err=%v", got, err)
	}
}
