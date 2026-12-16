package qimaisync

type Column struct {
	Source   string
	Target   string
	DataType string
	DDLType  string
}

type Table struct {
	Source  string
	Target  string
	Stage   string
	Columns []Column
	Keys    []string
}

// Tables returns independent copies of the only two supported source mappings.
func Tables() []Table {
	return []Table{
		{
			Source: "qimai_01_sales_order", Target: "QIMAI_01_SALES_ORDER", Stage: "QIMAI_SALES_STAGE",
			Keys: []string{"STORE_ID", "ORDER_NO"},
			Columns: []Column{
				{"订单号", "ORDER_NO", "NVARCHAR2", "NVARCHAR2(100)"},
				{"门店ID", "STORE_ID", "NVARCHAR2", "NVARCHAR2(100)"},
				{"门店名称", "STORE_NAME", "NVARCHAR2", "NVARCHAR2(500)"},
				{"门店编码", "STORE_CODE", "NVARCHAR2", "NVARCHAR2(500)"},
				{"下单时间", "ORDERED_AT", "TIMESTAMP", "TIMESTAMP(9)"},
				{"支付时间", "PAID_AT", "TIMESTAMP", "TIMESTAMP(9)"},
				{"完成时间", "COMPLETED_AT", "TIMESTAMP", "TIMESTAMP(9)"},
				{"订单状态编码", "ORDER_STATUS_CODE", "NVARCHAR2", "NVARCHAR2(500)"},
				{"订单状态", "ORDER_STATUS", "NVARCHAR2", "NVARCHAR2(500)"},
				{"订单支付状态编码", "PAY_STATUS_CODE", "NVARCHAR2", "NVARCHAR2(500)"},
				{"订单支付状态", "PAY_STATUS", "NVARCHAR2", "NVARCHAR2(500)"},
				{"订单应付（分）", "PAYABLE_AMOUNT_FEN", "NUMBER", "NUMBER"},
				{"订单折扣总金额（分）", "DISCOUNT_AMOUNT_FEN", "NUMBER", "NUMBER"},
				{"订单实付金额（分）", "PAID_AMOUNT_FEN", "NUMBER", "NUMBER"},
				{"订单商家实收金额（分）实付+美团团购券", "MERCHANT_RECEIPT_FEN", "NUMBER", "NUMBER"},
				{"订单退款金额（分）", "REFUND_AMOUNT_FEN", "NUMBER", "NUMBER"},
				{"退回余额的钱（分）", "BALANCE_REFUND_FEN", "NUMBER", "NUMBER"},
				{"退款状态编码", "REFUND_STATUS_CODE", "NVARCHAR2", "NVARCHAR2(500)"},
				{"退款状态", "REFUND_STATUS", "NVARCHAR2", "NVARCHAR2(500)"},
				{"桌台名称", "TABLE_NAME", "NVARCHAR2", "NVARCHAR2(500)"},
				{"桌区名称", "TABLE_AREA_NAME", "NVARCHAR2", "NVARCHAR2(500)"},
				{"下单人手机号", "BUYER_PHONE", "NVARCHAR2", "NVARCHAR2(500)"},
				{"支付人手机号", "PAYER_PHONE", "NVARCHAR2", "NVARCHAR2(500)"},
			},
		},
		{
			Source: "qimai_05_refund_order", Target: "QIMAI_05_REFUND_ORDER", Stage: "QIMAI_REFUND_STAGE",
			Keys: []string{"STORE_ID", "REFUND_NO"},
			Columns: []Column{
				{"订单号", "ORDER_NO", "NVARCHAR2", "NVARCHAR2(100)"},
				{"门店ID", "STORE_ID", "NVARCHAR2", "NVARCHAR2(100)"},
				{"门店名称", "STORE_NAME", "NVARCHAR2", "NVARCHAR2(500)"},
				{"门店编码", "STORE_CODE", "NVARCHAR2", "NVARCHAR2(500)"},
				{"退款单号", "REFUND_NO", "NVARCHAR2", "NVARCHAR2(256)"},
				{"退款对应的原订单号", "ORIGINAL_ORDER_NO", "NVARCHAR2", "NVARCHAR2(100)"},
				{"退款扣除商家实收金额", "MERCHANT_DEDUCT_AMOUNT", "NUMBER", "NUMBER"},
				{"退款金额（分）对应实付", "PAID_REFUND_AMOUNT_FEN", "NUMBER", "NUMBER"},
				{"退回余额的钱（分）", "BALANCE_REFUND_FEN", "NUMBER", "NUMBER"},
				{"退款申请时间", "REFUND_APPLIED_AT", "TIMESTAMP", "TIMESTAMP(9)"},
				{"退款处理时间", "REFUND_PROCESSED_AT", "TIMESTAMP", "TIMESTAMP(9)"},
				{"退款状态编码", "REFUND_STATUS_CODE", "NVARCHAR2", "NVARCHAR2(500)"},
				{"退款状态", "REFUND_STATUS", "NVARCHAR2", "NVARCHAR2(500)"},
				{"退款原因", "REFUND_REASON", "NCLOB", "NCLOB"},
				{"退款商品金额核对结果", "REFUND_AMOUNT_CHECK_RESULT", "NCLOB", "NCLOB"},
				{"退款级别编码", "REFUND_LEVEL_CODE", "NVARCHAR2", "NVARCHAR2(500)"},
				{"退款级别", "REFUND_LEVEL", "NVARCHAR2", "NVARCHAR2(500)"},
			},
		},
	}
}
