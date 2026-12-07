package handlers_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
)

func TestSaleDocuments_NFAndOrderOnConvertAndDetails(t *testing.T) {
	e := newSalesEnv(t)
	opp := e.openOpp(t)

	// open opportunity: NF/order belong to the sale, not the expectation
	assert.Equal(t, fasthttp.StatusBadRequest, e.details(t, opp, map[string]any{"invoice_number": "123"}))

	require.Equal(t, fasthttp.StatusOK, e.convert(t, opp, map[string]any{"realized_value": 1500.5, "invoice_number": " 000123 ", "order_number": "PV-77"}))
	got := e.reload(t, opp)
	assert.Equal(t, "000123", got.InvoiceNumber)
	assert.Equal(t, "PV-77", got.OrderNumber)
	assert.Nil(t, got.XProcessNumPedido, "manual order must not touch the X2 mirror")

	require.Equal(t, fasthttp.StatusOK, e.details(t, opp, map[string]any{"invoice_number": ""}))
	got = e.reload(t, opp)
	assert.Equal(t, "", got.InvoiceNumber)
	assert.Equal(t, "PV-77", got.OrderNumber)

	assert.Equal(t, fasthttp.StatusBadRequest, e.details(t, opp, map[string]any{"order_number": strings.Repeat("9", 61)}))
}
