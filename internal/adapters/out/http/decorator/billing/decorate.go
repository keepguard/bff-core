package billing

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/keepguard/bff-core/internal/adapters/out/http/decorator/observe"
	"github.com/keepguard/bff-core/internal/application/port"
	"github.com/keepguard/bff-core/internal/application/scope"
	"github.com/keepguard/bff-core/internal/infrastructure/metrics"
	"go.uber.org/zap"
)

type decorated struct {
	inner port.BillingClient
	cfg   observe.Config
}

func New(inner port.BillingClient, logger *zap.Logger, metrics *metrics.Metrics, serviceName string) port.BillingClient {
	if inner == nil {
		return nil
	}
	return &decorated{inner: inner, cfg: observe.Config{Logger: logger, Metrics: metrics, ServiceName: serviceName, Retry: observe.DefaultRetry()}}
}

// write devolve a configuração sem nova tentativa: escrita de cobrança (assinar, trocar, cancelar, reativar...)
// não pode ser repetida às cegas — um timeout pode ter sido aplicado no ms-billing, e a 2ª tentativa com a mesma
// Idempotency-Key volta erro (REQUEST_IN_PROGRESS) com a troca já feita. Quem decide repetir é quem chama.
func (d *decorated) write() observe.Config {
	cfg := d.cfg
	cfg.Retry = observe.RetryConfig{MaxAttempts: 1}
	return cfg
}

func (d *decorated) GetEntitlement(ctx context.Context, scope port.BillingScope) (json.RawMessage, error) {
	return observe.Call(d.cfg, "GetEntitlement", "GET", "/billing/entitlement", scope.CorrelationID, func() (json.RawMessage, error) {
		return d.inner.GetEntitlement(ctx, scope)
	})
}

func (d *decorated) GetCompanyEntitlement(ctx context.Context, scope port.BillingScope) (json.RawMessage, error) {
	return observe.Call(d.cfg, "GetCompanyEntitlement", "GET", "/billing/entitlement/company", scope.CorrelationID, func() (json.RawMessage, error) {
		return d.inner.GetCompanyEntitlement(ctx, scope)
	})
}

func (d *decorated) ListPlans(ctx context.Context, scope port.BillingScope) (json.RawMessage, error) {
	return observe.Call(d.cfg, "ListPlans", "GET", "/billing/plans", scope.CorrelationID, func() (json.RawMessage, error) {
		return d.inner.ListPlans(ctx, scope)
	})
}

func (d *decorated) SavePlan(ctx context.Context, scope port.BillingScope, body any) (json.RawMessage, error) {
	return observe.Call(d.write(), "SavePlan", "POST", "/billing/plans", scope.CorrelationID, func() (json.RawMessage, error) {
		return d.inner.SavePlan(ctx, scope, body)
	})
}

func (d *decorated) PatchPlan(ctx context.Context, scope port.BillingScope, code string, body any) (json.RawMessage, error) {
	return observe.Call(d.write(), "PatchPlan", "PATCH", "/billing/plans/{code}", scope.CorrelationID, func() (json.RawMessage, error) {
		return d.inner.PatchPlan(ctx, scope, code, body)
	})
}

func (d *decorated) DeletePlan(ctx context.Context, scope port.BillingScope, code string) error {
	_, err := observe.Call(d.write(), "DeletePlan", "DELETE", "/billing/plans/{code}", scope.CorrelationID, func() (json.RawMessage, error) {
		return nil, d.inner.DeletePlan(ctx, scope, code)
	})
	return err
}

func (d *decorated) GetGatewayAccount(ctx context.Context, scope port.BillingScope) (json.RawMessage, error) {
	return observe.Call(d.cfg, "GetGatewayAccount", "GET", "/billing/gateway-account", scope.CorrelationID, func() (json.RawMessage, error) {
		return d.inner.GetGatewayAccount(ctx, scope)
	})
}

func (d *decorated) PutGatewayAccount(ctx context.Context, scope port.BillingScope, body any) (json.RawMessage, error) {
	return observe.Call(d.write(), "PutGatewayAccount", "PUT", "/billing/gateway-account", scope.CorrelationID, func() (json.RawMessage, error) {
		return d.inner.PutGatewayAccount(ctx, scope, body)
	})
}

func (d *decorated) ListGatewayAccounts(ctx context.Context, scope port.BillingScope) (json.RawMessage, error) {
	return observe.Call(d.cfg, "ListGatewayAccounts", "GET", "/billing/gateway-accounts", scope.CorrelationID, func() (json.RawMessage, error) {
		return d.inner.ListGatewayAccounts(ctx, scope)
	})
}

func (d *decorated) PutGatewayAccountByGateway(ctx context.Context, scope port.BillingScope, gateway string, body any) (json.RawMessage, error) {
	return observe.Call(d.write(), "PutGatewayAccountByGateway", "PUT", "/billing/gateway-accounts/{gateway}", scope.CorrelationID, func() (json.RawMessage, error) {
		return d.inner.PutGatewayAccountByGateway(ctx, scope, gateway, body)
	})
}

func (d *decorated) SetPrimaryGateway(ctx context.Context, scope port.BillingScope, gateway string) (json.RawMessage, error) {
	return observe.Call(d.write(), "SetPrimaryGateway", "POST", "/billing/gateway-accounts/{gateway}/primary", scope.CorrelationID, func() (json.RawMessage, error) {
		return d.inner.SetPrimaryGateway(ctx, scope, gateway)
	})
}

func (d *decorated) GetSubscription(ctx context.Context, scope port.BillingScope) (json.RawMessage, error) {
	return observe.Call(d.cfg, "GetSubscription", "GET", "/billing/subscription", scope.CorrelationID, func() (json.RawMessage, error) {
		return d.inner.GetSubscription(ctx, scope)
	})
}

func (d *decorated) CreateSubscription(ctx context.Context, scope port.BillingScope, body any) (json.RawMessage, int, error) {
	type pair struct {
		raw    json.RawMessage
		status int
	}
	out, err := observe.Call(d.write(), "CreateSubscription", "POST", "/billing/subscriptions", scope.CorrelationID, func() (pair, error) {
		raw, status, callErr := d.inner.CreateSubscription(ctx, scope, body)
		return pair{raw: raw, status: status}, callErr
	})
	if err != nil {
		return nil, 0, err
	}
	return out.raw, out.status, nil
}

func (d *decorated) GrantLifetimeSubscription(ctx context.Context, scope port.BillingScope, body any) (json.RawMessage, error) {
	return observe.Call(d.write(), "GrantLifetimeSubscription", "POST", "/billing/subscriptions/grant-lifetime", scope.CorrelationID, func() (json.RawMessage, error) {
		return d.inner.GrantLifetimeSubscription(ctx, scope, body)
	})
}

func (d *decorated) CancelSubscription(ctx context.Context, scope port.BillingScope, id string, immediate bool) (json.RawMessage, error) {
	return observe.Call(d.write(), "CancelSubscription", "POST", "/billing/subscriptions/{id}/cancel", scope.CorrelationID, func() (json.RawMessage, error) {
		return d.inner.CancelSubscription(ctx, scope, id, immediate)
	})
}

func (d *decorated) ReactivateSubscription(ctx context.Context, scope port.BillingScope, id string, body any) (json.RawMessage, error) {
	return observe.Call(d.write(), "ReactivateSubscription", "POST", "/billing/subscriptions/{id}/reactivate", scope.CorrelationID, func() (json.RawMessage, error) {
		return d.inner.ReactivateSubscription(ctx, scope, id, body)
	})
}

func (d *decorated) PreviewPlanChange(ctx context.Context, scope port.BillingScope, id string, query map[string]string) (json.RawMessage, error) {
	return observe.Call(d.cfg, "PreviewPlanChange", "GET", "/billing/subscriptions/{id}/change-preview", scope.CorrelationID, func() (json.RawMessage, error) {
		return d.inner.PreviewPlanChange(ctx, scope, id, query)
	})
}

func (d *decorated) ChangePlan(ctx context.Context, scope port.BillingScope, id string, body any) (json.RawMessage, error) {
	return observe.Call(d.write(), "ChangePlan", "POST", "/billing/subscriptions/{id}/change-plan", scope.CorrelationID, func() (json.RawMessage, error) {
		return d.inner.ChangePlan(ctx, scope, id, body)
	})
}

func (d *decorated) ClearScheduledChange(ctx context.Context, scope port.BillingScope, id string) (json.RawMessage, error) {
	return observe.Call(d.write(), "ClearScheduledChange", "DELETE", "/billing/subscriptions/{id}/scheduled-change", scope.CorrelationID, func() (json.RawMessage, error) {
		return d.inner.ClearScheduledChange(ctx, scope, id)
	})
}

func (d *decorated) ListInvoices(ctx context.Context, scope port.BillingScope, query map[string]string) (json.RawMessage, error) {
	return observe.Call(d.cfg, "ListInvoices", "GET", "/billing/invoices", scope.CorrelationID, func() (json.RawMessage, error) {
		return d.inner.ListInvoices(ctx, scope, query)
	})
}

func (d *decorated) ListEntitlements(ctx context.Context, scope port.BillingScope, query map[string]string) (json.RawMessage, error) {
	return observe.Call(d.cfg, "ListEntitlements", "GET", "/billing/entitlements", scope.CorrelationID, func() (json.RawMessage, error) {
		return d.inner.ListEntitlements(ctx, scope, query)
	})
}

func (d *decorated) GetInvoice(ctx context.Context, scope port.BillingScope, id string) (json.RawMessage, error) {
	return observe.Call(d.cfg, "GetInvoice", "GET", "/billing/invoices/{id}", scope.CorrelationID, func() (json.RawMessage, error) {
		return d.inner.GetInvoice(ctx, scope, id)
	})
}

func (d *decorated) ForwardAsaasWebhook(ctx context.Context, accessToken string, body []byte) (json.RawMessage, int, error) {
	return d.inner.ForwardAsaasWebhook(ctx, accessToken, body)
}

func (d *decorated) ForwardStripeWebhook(ctx context.Context, companyRef, token string, body []byte) (json.RawMessage, int, error) {
	return d.inner.ForwardStripeWebhook(ctx, companyRef, token, body)
}

// Forward repete só leitura: escrita nova tem Idempotency-Key, e quem decide repetir é
// quem chama, para não cair em REQUEST_IN_PROGRESS com o primeiro pedido em curso.
func (d *decorated) Forward(ctx context.Context, scope port.BillingScope, call port.BillingCall) (port.BillingResponse, error) {
	cfg := d.cfg
	if call.Method != http.MethodGet {
		cfg.Retry = observe.RetryConfig{MaxAttempts: 1}
	}
	return observe.Call(cfg, call.Operation, call.Method, call.Endpoint, scope.CorrelationID, func() (port.BillingResponse, error) {
		return d.inner.Forward(ctx, scope, call)
	})
}

// ListSubscriptionItems (complementos §9.4): leitura com nova tentativa, como as outras leituras.
func (d *decorated) ListSubscriptionItems(ctx context.Context, scope port.BillingScope, id string) (json.RawMessage, error) {
	reader, ok := d.inner.(port.BillingItemsReader)
	if !ok {
		return nil, errItemsUnavailable
	}
	return observe.Call(d.cfg, "ListSubscriptionItems", "GET", "/billing/subscriptions/{id}/items", scope.CorrelationID, func() (json.RawMessage, error) {
		return reader.ListSubscriptionItems(ctx, scope, id)
	})
}

var errItemsUnavailable = scope.Unavailable("Billing indisponível")
