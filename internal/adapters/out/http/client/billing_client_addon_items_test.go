package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	domainclient "github.com/keepguard/bff-core/internal/application/port"
	"github.com/keepguard/bff-core/internal/infrastructure/config"
	"go.uber.org/zap"
)

// Complementos §9.4: a leitura dos itens vai a GET /subscriptions/:id/items com o JWT de quem chama, sem a chave
// de serviço (escrita de item nunca passa pelo bff-core).
func TestListSubscriptionItemsForwardsBearerOnly(t *testing.T) {
	var path, auth, key, user string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, auth, key, user = r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("X-Billing-Service-Key"), r.Header.Get("X-User-Id")
		_, _ = w.Write([]byte(`[]`))
	}))
	defer upstream.Close()
	cfg := &config.Config{}
	cfg.Services.Billing.BaseURL = upstream.URL
	reader, ok := NewBillingClient(cfg, zap.NewNop()).(domainclient.BillingItemsReader)
	if !ok {
		t.Fatal("o cliente do billing precisa ler itens")
	}
	ctx := domainclient.WithBearerToken(context.Background(), "token-da-pessoa")
	body, err := reader.ListSubscriptionItems(ctx, domainclient.BillingScope{CompanyID: "c", UserID: "u"}, "sub-1")
	if err != nil || string(body) != "[]" {
		t.Fatalf("body %s err %v", body, err)
	}
	if path != "/api/v1/billing/subscriptions/sub-1/items" || auth != "Bearer token-da-pessoa" || key != "" || user != "u" {
		t.Fatalf("pedido errado: path=%s auth=%t key=%t user=%s", path, auth != "", key != "", user)
	}
}

// O id entra escapado no caminho (defesa em profundidade; o handler já só deixa passar UUID).
func TestListSubscriptionItemsEscapesID(t *testing.T) {
	var raw string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw = r.URL.EscapedPath()
		_, _ = w.Write([]byte(`[]`))
	}))
	defer upstream.Close()
	cfg := &config.Config{}
	cfg.Services.Billing.BaseURL = upstream.URL
	reader := NewBillingClient(cfg, zap.NewNop()).(domainclient.BillingItemsReader)
	ctx := domainclient.WithBearerToken(context.Background(), "t")
	if _, err := reader.ListSubscriptionItems(ctx, domainclient.BillingScope{CompanyID: "c", UserID: "u"}, "../plans?x=1"); err != nil {
		t.Fatal(err)
	}
	if raw != "/api/v1/billing/subscriptions/..%2Fplans%3Fx=1/items" {
		t.Fatalf("caminho não escapado: %s", raw)
	}
}
