package data_ctrl

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"gin-biz-web-api/constant"
	"gin-biz-web-api/internal/service/data_svc"
	"gin-biz-web-api/pkg/database"
	"gin-biz-web-api/pkg/logger"

	"github.com/gin-gonic/gin"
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
