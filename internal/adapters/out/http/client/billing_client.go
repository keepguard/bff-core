package client

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-resty/resty/v2"
	domainclient "github.com/keepguard/bff-core/internal/application/port"
	"github.com/keepguard/bff-core/internal/infrastructure/config"
	"go.uber.org/zap"
)

// PayerCountryHeader leva ao ms-billing o país da conta (contrato pais-pagamento).
const PayerCountryHeader = "X-Payer-Country"

type billingClient struct {
	httpClient *resty.Client
	baseURL    string
	serviceKey string
	logger     *zap.Logger
}

func NewBillingClient(cfg *config.Config, logger *zap.Logger) domainclient.BillingClient {
	timeout := cfg.Services.Billing.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	httpClient := resty.New()
	httpClient.SetTimeout(timeout)
	httpClient.SetRetryCount(0)
	return &billingClient{httpClient: httpClient, baseURL: cfg.Services.Billing.BaseURL, serviceKey: strings.TrimSpace(cfg.BillingCore.ServiceKey), logger: logger}
}

func (c *billingClient) headers(ctx context.Context, scope domainclient.BillingScope) *resty.Request {
	req := c.httpClient.R().SetContext(ctx).
		SetHeader("X-Company-Id", scope.CompanyID).
		SetHeader("X-User-Id", scope.UserID).
		SetHeader("X-Caller-Admin", strconv.FormatBool(scope.Admin)).
		SetHeader("X-Correlation-ID", scope.CorrelationID)
	if token := strings.TrimSpace(domainclient.BearerTokenFromContext(ctx)); token != "" {
		req.SetHeader("Authorization", "Bearer "+strings.TrimPrefix(token, "Bearer "))
	}
	if scope.IdempotencyKey != "" {
		req.SetHeader("Idempotency-Key", scope.IdempotencyKey)
	}
	if scope.PayerCountry != "" {
		req.SetHeader(PayerCountryHeader, scope.PayerCountry)
	}
	if scope.OperatorID != "" {
		// Escrita de Operador: credencial do bff-core e quem opera. A chave nunca vai a log.
		req.SetHeader("X-Operator-Id", scope.OperatorID)
		if c.serviceKey != "" {
			req.SetHeader("X-Billing-Service-Key", c.serviceKey)
		}
		if scope.ClientIP != "" {
			req.SetHeader("X-Real-IP", scope.ClientIP)
		}
	}
	return req
}

func (c *billingClient) GetEntitlement(ctx context.Context, scope domainclient.BillingScope) (json.RawMessage, error) {
	return c.get(ctx, scope, "/api/v1/billing/entitlement", nil)
}

func (c *billingClient) GetCompanyEntitlement(ctx context.Context, scope domainclient.BillingScope) (json.RawMessage, error) {
	return c.get(ctx, scope, "/api/v1/billing/entitlement/company", nil)
}

func (c *billingClient) ListPlans(ctx context.Context, scope domainclient.BillingScope) (json.RawMessage, error) {
	return c.get(ctx, scope, "/api/v1/billing/plans", nil)
}

func (c *billingClient) SavePlan(ctx context.Context, scope domainclient.BillingScope, body any) (json.RawMessage, error) {
	return c.send(ctx, scope, "POST", "/api/v1/billing/plans", body, 201)
}

func (c *billingClient) PatchPlan(ctx context.Context, scope domainclient.BillingScope, code string, body any) (json.RawMessage, error) {
	return c.send(ctx, scope, "PATCH", "/api/v1/billing/plans/"+code, body, 200)
}

func (c *billingClient) DeletePlan(ctx context.Context, scope domainclient.BillingScope, code string) error {
	_, err := c.send(ctx, scope, "DELETE", "/api/v1/billing/plans/"+code, nil, 204)
	return err
}

func (c *billingClient) GetGatewayAccount(ctx context.Context, scope domainclient.BillingScope) (json.RawMessage, error) {
	return c.get(ctx, scope, "/api/v1/billing/gateway-account", nil)
}

func (c *billingClient) PutGatewayAccount(ctx context.Context, scope domainclient.BillingScope, body any) (json.RawMessage, error) {
	return c.send(ctx, scope, "PUT", "/api/v1/billing/gateway-account", body, 200)
}

func (c *billingClient) ListGatewayAccounts(ctx context.Context, scope domainclient.BillingScope) (json.RawMessage, error) {
	return c.get(ctx, scope, "/api/v1/billing/gateway-accounts", nil)
}

func (c *billingClient) PutGatewayAccountByGateway(ctx context.Context, scope domainclient.BillingScope, gateway string, body any) (json.RawMessage, error) {
	return c.send(ctx, scope, "PUT", "/api/v1/billing/gateway-accounts/"+gateway, body, 200)
}

func (c *billingClient) SetPrimaryGateway(ctx context.Context, scope domainclient.BillingScope, gateway string) (json.RawMessage, error) {
	return c.send(ctx, scope, "POST", "/api/v1/billing/gateway-accounts/"+gateway+"/primary", nil, 200)
}

func (c *billingClient) GetSubscription(ctx context.Context, scope domainclient.BillingScope) (json.RawMessage, error) {
	return c.get(ctx, scope, "/api/v1/billing/subscription", nil)
}

func (c *billingClient) CreateSubscription(ctx context.Context, scope domainclient.BillingScope, body any) (json.RawMessage, int, error) {
	resp, err := c.headers(ctx, scope).SetBody(body).Post(c.baseURL + "/api/v1/billing/subscriptions")
	if err != nil {
		return nil, 0, MapNetworkError(err, "ms-billing")
	}
	if resp.StatusCode() != 201 && resp.StatusCode() != 202 {
		return nil, resp.StatusCode(), MapHTTPError(resp.StatusCode(), resp.Body(), "ms-billing")
	}
	return cloneBody(resp.Body()), resp.StatusCode(), nil
}

func (c *billingClient) GrantLifetimeSubscription(ctx context.Context, scope domainclient.BillingScope, body any) (json.RawMessage, error) {
	return c.send(ctx, scope, "POST", "/api/v1/billing/subscriptions/grant-lifetime", body, 201)
}

func (c *billingClient) CancelSubscription(ctx context.Context, scope domainclient.BillingScope, id string, immediate bool) (json.RawMessage, error) {
	path := "/api/v1/billing/subscriptions/" + id + "/cancel"
	if immediate {
		path += "?immediate=true"
	}
	return c.send(ctx, scope, "POST", path, nil, 200)
}

func (c *billingClient) ReactivateSubscription(ctx context.Context, scope domainclient.BillingScope, id string, body any) (json.RawMessage, error) {
	return c.send(ctx, scope, "POST", "/api/v1/billing/subscriptions/"+id+"/reactivate", body, 200)
}

func (c *billingClient) PreviewPlanChange(ctx context.Context, scope domainclient.BillingScope, id string, query map[string]string) (json.RawMessage, error) {
	return c.get(ctx, scope, "/api/v1/billing/subscriptions/"+id+"/change-preview", query)
}

func (c *billingClient) ChangePlan(ctx context.Context, scope domainclient.BillingScope, id string, body any) (json.RawMessage, error) {
	return c.send(ctx, scope, "POST", "/api/v1/billing/subscriptions/"+id+"/change-plan", body, 200)
}

func (c *billingClient) ClearScheduledChange(ctx context.Context, scope domainclient.BillingScope, id string) (json.RawMessage, error) {
	return c.send(ctx, scope, "DELETE", "/api/v1/billing/subscriptions/"+id+"/scheduled-change", nil, 200)
}

func (c *billingClient) ListInvoices(ctx context.Context, scope domainclient.BillingScope, query map[string]string) (json.RawMessage, error) {
	return c.get(ctx, scope, "/api/v1/billing/invoices", query)
}

func (c *billingClient) ListEntitlements(ctx context.Context, scope domainclient.BillingScope, query map[string]string) (json.RawMessage, error) {
	return c.get(ctx, scope, "/api/v1/billing/entitlements", query)
}

func (c *billingClient) GetInvoice(ctx context.Context, scope domainclient.BillingScope, id string) (json.RawMessage, error) {
	return c.get(ctx, scope, "/api/v1/billing/invoices/"+id, nil)
}

func (c *billingClient) ForwardAsaasWebhook(ctx context.Context, accessToken string, body []byte) (json.RawMessage, int, error) {
	resp, err := c.httpClient.R().SetContext(ctx).
		SetHeader("Content-Type", "application/json").
		SetHeader("asaas-access-token", accessToken).
		SetBody(body).
		Post(c.baseURL + "/api/v1/billing/webhooks/asaas")
	if err != nil {
		return nil, 0, MapNetworkError(err, "ms-billing")
	}
	if resp.StatusCode() < 200 || resp.StatusCode() >= 300 {
		return nil, resp.StatusCode(), MapHTTPError(resp.StatusCode(), resp.Body(), "ms-billing")
	}
	return cloneBody(resp.Body()), resp.StatusCode(), nil
}

func (c *billingClient) ForwardStripeWebhook(ctx context.Context, companyRef, token string, body []byte) (json.RawMessage, int, error) {
	req := c.httpClient.R().SetContext(ctx).
		SetHeader("Content-Type", "application/json").
		SetBody(body)
	if strings.HasPrefix(token, "t=") || strings.Contains(token, "v1=") {
		req.SetHeader("stripe-signature", token)
	} else {
		req.SetHeader("x-webhook-token", token)
	}
	path := "/api/v1/billing/webhooks/stripe"
	if companyRef != "" {
		// S1c §2: destino por company; o ms-billing confere o HMAC só com o segredo dela.
		path += "/" + url.PathEscape(companyRef)
	}
	resp, err := req.Post(c.baseURL + path)
	if err != nil {
		return nil, 0, MapNetworkError(err, "ms-billing")
	}
	if resp.StatusCode() < 200 || resp.StatusCode() >= 300 {
		return nil, resp.StatusCode(), MapHTTPError(resp.StatusCode(), resp.Body(), "ms-billing")
	}
	return cloneBody(resp.Body()), resp.StatusCode(), nil
}

func (c *billingClient) get(ctx context.Context, scope domainclient.BillingScope, path string, query map[string]string) (json.RawMessage, error) {
	req := c.headers(ctx, scope)
	for key, value := range query {
		if strings.TrimSpace(value) != "" {
			req.SetQueryParam(key, value)
		}
	}
	resp, err := req.Get(c.baseURL + path)
	if err != nil {
		return nil, MapNetworkError(err, "ms-billing")
	}
	if resp.StatusCode() != 200 {
		return nil, MapHTTPError(resp.StatusCode(), resp.Body(), "ms-billing")
	}
	return cloneBody(resp.Body()), nil
}

func (c *billingClient) send(ctx context.Context, scope domainclient.BillingScope, method, path string, body any, want int) (json.RawMessage, error) {
	req := c.headers(ctx, scope)
	if body != nil {
		req.SetBody(body)
	}
	var resp *resty.Response
	var err error
	url := c.baseURL + path
	switch method {
	case "POST":
		resp, err = req.Post(url)
	case "PUT":
		resp, err = req.Put(url)
	case "PATCH":
		resp, err = req.Patch(url)
	case "DELETE":
		resp, err = req.Delete(url)
	default:
		resp, err = req.Get(url)
	}
	if err != nil {
		return nil, MapNetworkError(err, "ms-billing")
	}
	if resp.StatusCode() != want {
		return nil, MapHTTPError(resp.StatusCode(), resp.Body(), "ms-billing")
	}
	return cloneBody(resp.Body()), nil
}

// Forward repassa as rotas novas da Cobrança: qualquer 2xx é sucesso, com o status dele.
func (c *billingClient) Forward(ctx context.Context, scope domainclient.BillingScope, call domainclient.BillingCall) (domainclient.BillingResponse, error) {
	req := c.headers(ctx, scope)
	for key, value := range call.Query {
		if strings.TrimSpace(value) != "" {
			req.SetQueryParam(key, value)
		}
	}
	if call.Body != nil {
		req.SetBody(call.Body)
	}
	resp, err := req.Execute(call.Method, c.baseURL+call.Path)
	if err != nil {
		return domainclient.BillingResponse{}, MapNetworkError(err, "ms-billing")
	}
	if resp.StatusCode() < 200 || resp.StatusCode() >= 300 {
		return domainclient.BillingResponse{}, MapHTTPError(resp.StatusCode(), resp.Body(), "ms-billing")
	}
	return domainclient.BillingResponse{Status: resp.StatusCode(), Body: cloneBody(resp.Body())}, nil
}

// ListSubscriptionItems lê GET /api/v1/billing/subscriptions/:id/items (complementos §9.4, só leitura) com o JWT de
// quem chama: o billing devolve só os itens do próprio pagador, ou de qualquer um da company para billing:admin.
func (c *billingClient) ListSubscriptionItems(ctx context.Context, scope domainclient.BillingScope, id string) (json.RawMessage, error) {
	return c.get(ctx, scope, "/api/v1/billing/subscriptions/"+url.PathEscape(id)+"/items", nil)
}
