package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	appbilling "github.com/keepguard/bff-core/internal/application/billing"
	"github.com/keepguard/bff-core/internal/application/port"
	"github.com/keepguard/bff-core/internal/pkg"
	"go.uber.org/zap"
)

type stubItemsClient struct {
	stubBillingClient
	ids []string
}

func (s *stubItemsClient) ListSubscriptionItems(_ context.Context, _ port.BillingScope, id string) (json.RawMessage, error) {
	s.ids = append(s.ids, id)
	return json.RawMessage(`[]`), nil
}

// GET /core/billing/subscriptions/:id/items: só UUID chega ao billing; o resto é 404 sem chamada (o id entra no caminho).
func TestListBillingSubscriptionItems_ValidatesPathID(t *testing.T) {
	claims := &pkg.JWTClaims{UserID: "6f1c7c43-0000-4000-8000-0000000000aa", Roles: []string{"USER"}}
	for _, bad := range []string{"nao-e-uuid", "..%2F..%2Fplans", "6f1c7c43-0000-4000-8000-000000000001?x=1", ""} {
		stub := &stubItemsClient{}
		h := NewBillingHandlers(appbilling.NewBillingPort(stub), zap.NewNop())
		c, rec := billingContext(http.MethodGet, "/core/billing/subscriptions/x/items", "", claims)
		c.SetParamNames("id")
		c.SetParamValues(bad)
		if err := h.ListBillingSubscriptionItemsHandler(c); err != nil {
			t.Fatal(err)
		}
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%q: status %d body %s", bad, rec.Code, rec.Body.String())
		}
		if len(stub.ids) != 0 {
			t.Fatalf("%q: chamou o billing com %v", bad, stub.ids)
		}
	}

	stub := &stubItemsClient{}
	h := NewBillingHandlers(appbilling.NewBillingPort(stub), zap.NewNop())
	c, rec := billingContext(http.MethodGet, "/core/billing/subscriptions/x/items", "", claims)
	c.SetParamNames("id")
	c.SetParamValues("6F1C7C43-0000-4000-8000-000000000001")
	if err := h.ListBillingSubscriptionItemsHandler(c); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
	if len(stub.ids) != 1 || stub.ids[0] != "6f1c7c43-0000-4000-8000-000000000001" {
		t.Fatalf("id normalizado esperado, veio %v", stub.ids)
	}
}
