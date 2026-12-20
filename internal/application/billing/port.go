package billing

import (
	"context"
	"encoding/json"

	"github.com/keepguard/bff-core/internal/application/port"
	"github.com/keepguard/bff-core/internal/application/scope"
)

type BillingPort interface {
	GetEntitlement(ctx context.Context, scope port.BillingScope) (json.RawMessage, error)
	GetCompanyEntitlement(ctx context.Context, scope port.BillingScope) (json.RawMessage, error)
	ListPlans(ctx context.Context, scope port.BillingScope) (json.RawMessage, error)
	SavePlan(ctx context.Context, scope port.BillingScope, body any) (json.RawMessage, error)
	PatchPlan(ctx context.Context, scope port.BillingScope, code string, body any) (json.RawMessage, error)
	DeletePlan(ctx context.Context, scope port.BillingScope, code string) error
	GetGatewayAccount(ctx context.Context, scope port.BillingScope) (json.RawMessage, error)
	PutGatewayAccount(ctx context.Context, scope port.BillingScope, body any) (json.RawMessage, error)
	ListGatewayAccounts(ctx context.Context, scope port.BillingScope) (json.RawMessage, error)
	PutGatewayAccountByGateway(ctx context.Context, scope port.BillingScope, gateway string, body any) (json.RawMessage, error)
	SetPrimaryGateway(ctx context.Context, scope port.BillingScope, gateway string) (json.RawMessage, error)
	GetSubscription(ctx context.Context, scope port.BillingScope) (json.RawMessage, error)
	CreateSubscription(ctx context.Context, scope port.BillingScope, body any) (json.RawMessage, int, error)
	GrantLifetimeSubscription(ctx context.Context, scope port.BillingScope, body any) (json.RawMessage, error)
	CancelSubscription(ctx context.Context, scope port.BillingScope, id string, immediate bool) (json.RawMessage, error)
	ReactivateSubscription(ctx context.Context, scope port.BillingScope, id string, body any) (json.RawMessage, error)
	PreviewPlanChange(ctx context.Context, scope port.BillingScope, id string, query map[string]string) (json.RawMessage, error)
	ChangePlan(ctx context.Context, scope port.BillingScope, id string, body any) (json.RawMessage, error)
	ClearScheduledChange(ctx context.Context, scope port.BillingScope, id string) (json.RawMessage, error)
	ListInvoices(ctx context.Context, scope port.BillingScope, query map[string]string) (json.RawMessage, error)
	ListEntitlements(ctx context.Context, scope port.BillingScope, query map[string]string) (json.RawMessage, error)
	GetInvoice(ctx context.Context, scope port.BillingScope, id string) (json.RawMessage, error)
	ForwardAsaasWebhook(ctx context.Context, accessToken string, body []byte) (json.RawMessage, int, error)
	ForwardStripeWebhook(ctx context.Context, companyRef, token string, body []byte) (json.RawMessage, int, error)
	Forward(ctx context.Context, scope port.BillingScope, call port.BillingCall) (port.BillingResponse, error)
}

type service struct {
	client port.BillingClient
}

func NewBillingPort(client port.BillingClient) BillingPort {
	if client == nil {
		return nil
	}
	return &service{client: client}
}

func (s *service) require() error {
	if s == nil || s.client == nil {
		return scope.Unavailable("Billing indisponível")
	}
	return nil
}

func (s *service) GetEntitlement(ctx context.Context, scope port.BillingScope) (json.RawMessage, error) {
	if err := s.require(); err != nil {
		return nil, err
	}
	return s.client.GetEntitlement(ctx, scope)
}

func (s *service) GetCompanyEntitlement(ctx context.Context, scope port.BillingScope) (json.RawMessage, error) {
	if err := s.require(); err != nil {
		return nil, err
	}
	return s.client.GetCompanyEntitlement(ctx, scope)
}

func (s *service) ListPlans(ctx context.Context, scope port.BillingScope) (json.RawMessage, error) {
	if err := s.require(); err != nil {
		return nil, err
	}
	return s.client.ListPlans(ctx, scope)
}

func (s *service) SavePlan(ctx context.Context, scope port.BillingScope, body any) (json.RawMessage, error) {
	if err := s.require(); err != nil {
		return nil, err
	}
	return s.client.SavePlan(ctx, scope, body)
}

func (s *service) PatchPlan(ctx context.Context, scope port.BillingScope, code string, body any) (json.RawMessage, error) {
	if err := s.require(); err != nil {
		return nil, err
	}
	return s.client.PatchPlan(ctx, scope, code, body)
}

func (s *service) DeletePlan(ctx context.Context, scope port.BillingScope, code string) error {
	if err := s.require(); err != nil {
		return err
	}
	return s.client.DeletePlan(ctx, scope, code)
}

func (s *service) GetGatewayAccount(ctx context.Context, scope port.BillingScope) (json.RawMessage, error) {
	if err := s.require(); err != nil {
		return nil, err
	}
	return s.client.GetGatewayAccount(ctx, scope)
}

func (s *service) PutGatewayAccount(ctx context.Context, scope port.BillingScope, body any) (json.RawMessage, error) {
	if err := s.require(); err != nil {
		return nil, err
	}
	return s.client.PutGatewayAccount(ctx, scope, body)
}

func (s *service) ListGatewayAccounts(ctx context.Context, scope port.BillingScope) (json.RawMessage, error) {
	if err := s.require(); err != nil {
		return nil, err
	}
	return s.client.ListGatewayAccounts(ctx, scope)
}

func (s *service) PutGatewayAccountByGateway(ctx context.Context, scope port.BillingScope, gateway string, body any) (json.RawMessage, error) {
	if err := s.require(); err != nil {
		return nil, err
	}
	return s.client.PutGatewayAccountByGateway(ctx, scope, gateway, body)
}

func (s *service) SetPrimaryGateway(ctx context.Context, scope port.BillingScope, gateway string) (json.RawMessage, error) {
	if err := s.require(); err != nil {
		return nil, err
	}
	return s.client.SetPrimaryGateway(ctx, scope, gateway)
}

func (s *service) GetSubscription(ctx context.Context, scope port.BillingScope) (json.RawMessage, error) {
	if err := s.require(); err != nil {
		return nil, err
	}
	return s.client.GetSubscription(ctx, scope)
}

func (s *service) CreateSubscription(ctx context.Context, scope port.BillingScope, body any) (json.RawMessage, int, error) {
	if err := s.require(); err != nil {
		return nil, 0, err
	}
	return s.client.CreateSubscription(ctx, scope, body)
}

func (s *service) GrantLifetimeSubscription(ctx context.Context, scope port.BillingScope, body any) (json.RawMessage, error) {
	if err := s.require(); err != nil {
		return nil, err
	}
	return s.client.GrantLifetimeSubscription(ctx, scope, body)
}

func (s *service) CancelSubscription(ctx context.Context, scope port.BillingScope, id string, immediate bool) (json.RawMessage, error) {
	if err := s.require(); err != nil {
		return nil, err
	}
	return s.client.CancelSubscription(ctx, scope, id, immediate)
}

func (s *service) ReactivateSubscription(ctx context.Context, scope port.BillingScope, id string, body any) (json.RawMessage, error) {
	if err := s.require(); err != nil {
		return nil, err
	}
	return s.client.ReactivateSubscription(ctx, scope, id, body)
}

func (s *service) PreviewPlanChange(ctx context.Context, scope port.BillingScope, id string, query map[string]string) (json.RawMessage, error) {
	if err := s.require(); err != nil {
		return nil, err
	}
	return s.client.PreviewPlanChange(ctx, scope, id, query)
}

func (s *service) ChangePlan(ctx context.Context, scope port.BillingScope, id string, body any) (json.RawMessage, error) {
	if err := s.require(); err != nil {
		return nil, err
	}
	return s.client.ChangePlan(ctx, scope, id, body)
}

func (s *service) ClearScheduledChange(ctx context.Context, scope port.BillingScope, id string) (json.RawMessage, error) {
	if err := s.require(); err != nil {
		return nil, err
	}
	return s.client.ClearScheduledChange(ctx, scope, id)
}

func (s *service) ListInvoices(ctx context.Context, scope port.BillingScope, query map[string]string) (json.RawMessage, error) {
	if err := s.require(); err != nil {
		return nil, err
	}
	return s.client.ListInvoices(ctx, scope, query)
}

func (s *service) ListEntitlements(ctx context.Context, scope port.BillingScope, query map[string]string) (json.RawMessage, error) {
	if err := s.require(); err != nil {
		return nil, err
	}
	return s.client.ListEntitlements(ctx, scope, query)
}

func (s *service) GetInvoice(ctx context.Context, scope port.BillingScope, id string) (json.RawMessage, error) {
	if err := s.require(); err != nil {
		return nil, err
	}
	return s.client.GetInvoice(ctx, scope, id)
}

func (s *service) ForwardAsaasWebhook(ctx context.Context, accessToken string, body []byte) (json.RawMessage, int, error) {
	if err := s.require(); err != nil {
		return nil, 0, err
	}
	return s.client.ForwardAsaasWebhook(ctx, accessToken, body)
}

func (s *service) ForwardStripeWebhook(ctx context.Context, companyRef, token string, body []byte) (json.RawMessage, int, error) {
	if err := s.require(); err != nil {
		return nil, 0, err
	}
	return s.client.ForwardStripeWebhook(ctx, companyRef, token, body)
}

func (s *service) Forward(ctx context.Context, scope port.BillingScope, call port.BillingCall) (port.BillingResponse, error) {
	if err := s.require(); err != nil {
		return port.BillingResponse{}, err
	}
	return s.client.Forward(ctx, scope, call)
}

// ListSubscriptionItems é a leitura dos itens de complemento (complementos §9.4). Fora de BillingPort de propósito:
// o handler a acha por asserção, e quem já implementa a porta não muda.
func (s *service) ListSubscriptionItems(ctx context.Context, sc port.BillingScope, id string) (json.RawMessage, error) {
	if err := s.require(); err != nil {
		return nil, err
	}
	reader, ok := s.client.(port.BillingItemsReader)
	if !ok {
		return nil, scope.Unavailable("Billing indisponível")
	}
	return reader.ListSubscriptionItems(ctx, sc, id)
}
