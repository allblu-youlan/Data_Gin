package send

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"strings"
	"time"

	"gin-biz-web-api/pkg/config"
	"gin-biz-web-api/pkg/orderpush"
	"gin-biz-web-api/pkg/shanghaimall"
)

type QimaiMallTarget = orderpush.QimaiMallTarget

type QimaiMallOrder struct {
	Refund                             bool
	OrderNo, RefundNo, OriginalOrderNo string
	AmountFen                          int64
	CompletedAt                        *time.Time
	TransactionSerial                  uint64
}

type kerryDeliveryFailure struct{ cause error }

func (e *kerryDeliveryFailure) Error() string             { return e.cause.Error() }
func (e *kerryDeliveryFailure) Unwrap() error             { return e.cause }
func (e *kerryDeliveryFailure) SafeFailureReason() string { return e.cause.Error() }

// SendQimaiMallOrder returns a nil result for preflight failures. Once a request has
// been attempted, err indicates that the outcome could not be confirmed. An explicit
// business rejection returns a result with Success false and no error.
func SendQimaiMallOrder(ctx context.Context, target QimaiMallTarget, order QimaiMallOrder) (*SalesDataResult, error) {
	if order.CompletedAt == nil || order.CompletedAt.IsZero() {
		return nil, errors.New("missing Qimai transaction time")
	}
	doc := order.OrderNo
	fen := order.AmountFen
	if order.Refund {
		doc = order.RefundNo
		if fen == 0 || fen == math.MinInt64 {
			return nil, errors.New("invalid Qimai refund amount")
		}
		if fen < 0 {
			fen = -fen
		}
	} else if fen < 0 {
		return nil, errors.New("negative Qimai sale amount")
	}
	if strings.TrimSpace(doc) == "" {
		return nil, errors.New("missing Qimai transaction number")
	}
	amount := fmt.Sprintf("%d.%02d", fen/100, fen%100)
	switch target.Protocol {
	case "henglong":
		if target.StoreCode == "" || target.MallItemCode == "" {
			return nil, errors.New("missing Henglong store or item code")
		}
		saleType := "SA"
		if order.Refund {
			saleType = "SR"
			amount = "-" + amount
		}
		body := buildHenglongXML(amount, doc, order.CompletedAt, target.StoreCode, target.MallItemCode, saleType)
		result, err := sendPostRequestWithResult(ctx, body)
		if err != nil {
			return result, err
		}
		result.Success = false
		result.ResponseBody = redactSalesXML(result.ResponseBody)
		if err := requireMallHTTPResult(result.HTTPStatus); err != nil {
			return result, err
		}
		result.Success, err = qimaiHenglongOutcome(result.ResponseBody, doc)
		return result, err
	case "xian":
		saleType := "1"
		if order.Refund {
			saleType = "-1"
		}
		return sendQimaiXian(ctx, target, SaleData{
			Time:            order.CompletedAt.Format(time.DateTime),
			DealNo:          doc,
			Money:           amount,
			ReceivableMoney: amount,
			DiscountMoney:   "0",
			Type:            saleType,
			GoodsList:       []string{},
		})
	case "kerry":
		paid := float64(fen) / 100
		orderType := "NOR"
		if order.Refund {
			paid = -paid
			orderType = "RET"
		}
		result, err := shanghaimall.PushKerryWithPrefix(ctx, target.KerryEnvPrefix, shanghaimall.RetailOrder{
			DocNo: "Q" + doc, DocKey: doc, OrderTypeCode: orderType, SaleTime: order.CompletedAt.Format(time.DateTime),
			Amount: paid, ListAmount: paid, TransactionSerial: order.TransactionSerial,
		})
		if err != nil {
			err = &kerryDeliveryFailure{cause: err}
		}
		if result == nil {
			return nil, err
		}
		requestBody, marshalErr := json.Marshal(result.RequestBody)
		return &SalesDataResult{
			RequestBody: string(requestBody), ResponseBody: result.ResponseBody,
			HTTPStatus: result.HTTPStatus, Success: result.Success,
		}, errors.Join(err, marshalErr)
	default:
		return nil, fmt.Errorf("unsupported Qimai mall protocol %q", target.Protocol)
	}
}

func requireMallHTTPResult(status int) error {
	if status < http.StatusOK || status >= http.StatusMultipleChoices {
		return fmt.Errorf("unconfirmed mall response: HTTP %d", status)
	}
	return nil
}

func qimaiHenglongOutcome(body, doc string) (bool, error) {
	body = strings.TrimSpace(body)
	if body == "上传成功" {
		return true, nil
	}
	var response henglongSalesReply
	if err := xml.Unmarshal([]byte(body), &response); err != nil {
		return false, fmt.Errorf("invalid Henglong response: %w", err)
	}
	var code string
	switch response.XMLName.Local {
	case "Envelope":
		code = response.Result.Code
		if echoed := strings.TrimSpace(response.Result.DocNo); echoed != "" && echoed != doc {
			return false, errors.New("Henglong response transaction number differs from request")
		}
	case "header":
		code = response.Code
	case "responsecode":
		code = response.Text
	}
	code = strings.TrimSpace(code)
	if code == "" {
		return false, errors.New("missing Henglong response code")
	}
	return code == "0" || response.sameTransactionExists(doc), nil
}

func sendQimaiXian(ctx context.Context, target QimaiMallTarget, data SaleData) (*SalesDataResult, error) {
	endpoint := target.XianURL
	if endpoint == "" {
		endpoint = config.GetString("cfg.xian.url")
	}
	secret := ""
	data.ShopID, data.ShopName = target.XianShopID, target.XianShopName
	if data.ShopID == "" && data.ShopName == "" && target.XianAppSecretEnv == "" {
		data.ShopID = config.GetString("cfg.xian.shop_id")
		data.ShopName = config.GetString("cfg.xian.shop_name")
		secret = config.GetString("cfg.xian.app_secret")
	} else {
		secret = os.Getenv(target.XianAppSecretEnv)
	}
	if endpoint == "" || data.ShopID == "" || data.ShopName == "" || secret == "" {
		return nil, errors.New("incomplete Xian endpoint, store identity or secret")
	}
	ctx, cancel := context.WithTimeout(ctx, salesRequestTimeout)
	defer cancel()
	request, body, err := newXianSaleRequest(ctx, endpoint, secret, data)
	if err != nil {
		return nil, err
	}
	result := &SalesDataResult{RequestBody: body}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return result, err
	}
	defer response.Body.Close()
	result.HTTPStatus = response.StatusCode
	raw, err := io.ReadAll(response.Body)
	result.ResponseBody = strings.NewReplacer(secret, "***", request.Header.Get("signature"), "***").Replace(string(raw))
	if err != nil {
		return result, err
	}
	if err := requireMallHTTPResult(result.HTTPStatus); err != nil {
		return result, err
	}
	var reply Response
	if err := json.Unmarshal(raw, &reply); err != nil {
		return result, fmt.Errorf("invalid Xian response: %w", err)
	}
	if strings.TrimSpace(reply.ErrorCode) == "" {
		return result, errors.New("missing Xian response errorCode")
	}
	result.Success = reply.ErrorCode == "0"
	return result, nil
}
