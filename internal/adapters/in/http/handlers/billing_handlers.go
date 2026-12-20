package handlers

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/google/uuid"
	middlewarePkg "github.com/keepguard/bff-core/internal/adapters/in/http/middleware"
	"github.com/keepguard/bff-core/internal/application/billing"
	appdto "github.com/keepguard/bff-core/internal/application/dto"
	"github.com/keepguard/bff-core/internal/application/port"
	"github.com/keepguard/bff-core/internal/infrastructure/clientip"
	"github.com/keepguard/bff-core/internal/pkg"
	"github.com/labstack/echo/v4"
	"go.uber.org/zap"
)

const asaasWebhookMaxBytes = 512 * 1024

type BillingHandlers struct {
	billing billing.BillingPort
	users   port.UserClient
	logger  *zap.Logger
}

func NewBillingHandlers(billingPort billing.BillingPort, logger *zap.Logger) *BillingHandlers {
	if logger == nil {
		logger = zap.NewNop()
	}
	return &BillingHandlers{billing: billingPort, logger: logger}
}

func (h *BillingHandlers) WithUsers(users port.UserClient) *BillingHandlers {
	h.users = users
	return h
}

func (h *BillingHandlers) GetBillingEntitlementHandler(c echo.Context) error {
	return h.proxy(c, http.StatusOK, func(ctx echo.Context, scope port.BillingScope) (json.RawMessage, error) {
		return h.billing.GetEntitlement(ctx.Request().Context(), scope)
	})
}

// ListBillingPlansHandler é GET /plans. Sem parâmetro, a tabela em reais (como sempre). `currency` (3 letras,
// nunca ALL: essa é só do admin) e `region` escolhem a tabela da moeda da conta, para a vitrine mostrar o
// mesmo valor que o Stripe vai cobrar.
func (h *BillingHandlers) ListBillingPlansHandler(c echo.Context) error {
	if query := billingListQuery(c, "currency", "region"); len(query) > 0 {
		currency := strings.ToUpper(query["currency"])
		region := strings.ToUpper(query["region"])
		if len(currency) != 3 || currency == "ALL" || !isAlphaUpper(currency) || len(region) > 8 || (region != "" && !isAlphaUpper(region)) {
			return c.JSON(http.StatusBadRequest, map[string]any{"title": "invalid_currency", "status": http.StatusBadRequest})
		}
		query["currency"] = currency
		if region != "" {
			query["region"] = region
		}
		return h.forward(c, port.BillingCall{Operation: "ListPlans", Method: http.MethodGet, Path: billingAPIBase + "/plans", Endpoint: "/billing/plans", Query: query})
	}
	return h.proxy(c, http.StatusOK, func(ctx echo.Context, scope port.BillingScope) (json.RawMessage, error) {
		return h.billing.ListPlans(ctx.Request().Context(), scope)
	})
}

func (h *BillingHandlers) CreateBillingPlanHandler(c echo.Context) error {
	body, err := bindBillingJSON(c)
	if err != nil {
		return err
	}
	return h.proxy(c, http.StatusCreated, func(ctx echo.Context, scope port.BillingScope) (json.RawMessage, error) {
		return h.billing.SavePlan(ctx.Request().Context(), scope, body)
	})
}

func (h *BillingHandlers) PatchBillingPlanHandler(c echo.Context) error {
	body, err := bindBillingJSON(c)
	if err != nil {
		return err
	}
	code := c.Param("code")
	return h.proxy(c, http.StatusOK, func(ctx echo.Context, scope port.BillingScope) (json.RawMessage, error) {
		return h.billing.PatchPlan(ctx.Request().Context(), scope, code, body)
	})
}

func (h *BillingHandlers) DeleteBillingPlanHandler(c echo.Context) error {
	code := c.Param("code")
	scope, ok, respErr := h.guard(c)
	if !ok {
		return respErr
	}
	if err := h.billing.DeletePlan(c.Request().Context(), scope, code); err != nil {
		return handleError(c, err, scope.CorrelationID)
	}
	return c.NoContent(http.StatusNoContent)
}

func (h *BillingHandlers) GetBillingGatewayAccountHandler(c echo.Context) error {
	return h.proxy(c, http.StatusOK, func(ctx echo.Context, scope port.BillingScope) (json.RawMessage, error) {
		return h.billing.GetGatewayAccount(ctx.Request().Context(), scope)
	})
}

func (h *BillingHandlers) PutBillingGatewayAccountHandler(c echo.Context) error {
	body, err := bindBillingJSON(c)
	if err != nil {
		return err
	}
	return h.proxy(c, http.StatusOK, func(ctx echo.Context, scope port.BillingScope) (json.RawMessage, error) {
		return h.billing.PutGatewayAccount(ctx.Request().Context(), scope, body)
	})
}

func (h *BillingHandlers) ListBillingGatewayAccountsHandler(c echo.Context) error {
	return h.proxy(c, http.StatusOK, func(ctx echo.Context, scope port.BillingScope) (json.RawMessage, error) {
		return h.billing.ListGatewayAccounts(ctx.Request().Context(), scope)
	})
}

func (h *BillingHandlers) PutBillingGatewayAccountByGatewayHandler(c echo.Context) error {
	body, err := bindBillingJSON(c)
	if err != nil {
		return err
	}
	gateway := c.Param("gateway")
	return h.proxy(c, http.StatusOK, func(ctx echo.Context, scope port.BillingScope) (json.RawMessage, error) {
		return h.billing.PutGatewayAccountByGateway(ctx.Request().Context(), scope, gateway, body)
	})
}

func (h *BillingHandlers) SetPrimaryBillingGatewayHandler(c echo.Context) error {
	gateway := c.Param("gateway")
	return h.proxy(c, http.StatusOK, func(ctx echo.Context, scope port.BillingScope) (json.RawMessage, error) {
		return h.billing.SetPrimaryGateway(ctx.Request().Context(), scope, gateway)
	})
}

func (h *BillingHandlers) GetBillingSubscriptionHandler(c echo.Context) error {
	return h.proxy(c, http.StatusOK, func(ctx echo.Context, scope port.BillingScope) (json.RawMessage, error) {
		return h.billing.GetSubscription(ctx.Request().Context(), scope)
	})
}

func (h *BillingHandlers) CreateBillingSubscriptionHandler(c echo.Context) error {
	body, err := bindBillingJSON(c)
	if err != nil {
		return err
	}
	if c.Response().Committed {
		return nil
	}
	scope, ok, respErr := h.guard(c)
	if !ok {
		return respErr
	}
	claims := middlewarePkg.GetClaimsFromContext(c)
	// MANAGER opera a org e não assina. ADMIN/SYSTEM podem ter plano próprio.
	if claims != nil && pkg.HasAnyRole(claims.Roles, "MANAGER") && !pkg.HasAnyRole(claims.Roles, "ADMIN", "SYSTEM") {
		return handleError(c, pkg.NewAppError(
			"BILLING_PAYER_OPS",
			"Quem opera a organização não assina",
			http.StatusForbidden,
		), scope.CorrelationID)
	}
	if ok, respErr := h.attachPayerCountry(c, &scope); !ok {
		return respErr
	}
	if attachErr := h.attachPayerProfile(c, body, scope); attachErr != nil {
		return handleError(c, attachErr, scope.CorrelationID)
	}
	h.attachSessionSnapshot(c, body, claims)
	// Assinatura é sempre do caller: não marcar X-Caller-Admin (evita BILLING_PAYER_OPS no MS).
	payerScope := scope
	payerScope.Admin = false
	result, status, callErr := h.billing.CreateSubscription(c.Request().Context(), payerScope, body)
	if callErr != nil {
		return handleError(c, callErr, scope.CorrelationID)
	}
	if status == 0 {
		status = http.StatusCreated
	}
	return writeRaw(c, status, result)
}

func (h *BillingHandlers) GrantLifetimeBillingSubscriptionHandler(c echo.Context) error {
	body, err := bindBillingJSON(c)
	if err != nil {
		return err
	}
	return h.proxy(c, http.StatusCreated, func(ctx echo.Context, scope port.BillingScope) (json.RawMessage, error) {
		return h.billing.GrantLifetimeSubscription(ctx.Request().Context(), scope, body)
	})
}

func (h *BillingHandlers) LookupBillingUserHandler(c echo.Context) error {
	scope, ok, respErr := h.guard(c)
	if !ok {
		return respErr
	}
	q := strings.TrimSpace(c.QueryParam("q"))
	if q == "" {
		q = strings.TrimSpace(c.QueryParam("email"))
	}
	if q == "" {
		return c.JSON(http.StatusBadRequest, pkg.ErrorResponse{
			Error:         "VALIDATION_ERROR",
			Message:       "Informe o e-mail do usuário para busca",
			CorrelationID: scope.CorrelationID,
		})
	}
	if h.users == nil {
		return c.JSON(http.StatusServiceUnavailable, pkg.ErrorResponse{
			Error:         "SERVICE_UNAVAILABLE",
			Message:       "Serviço de usuários indisponível",
			CorrelationID: scope.CorrelationID,
		})
	}
	tenantID := middlewarePkg.GetTenantId(c)
	user, err := h.users.GetByEmail(c.Request().Context(), q, tenantID, scope.CompanyID, scope.CorrelationID)
	if err != nil {
		h.logger.Warn("Falha ao buscar usuário por email no lookup de billing",
			zap.String("correlationId", scope.CorrelationID),
			zap.String("companyId", scope.CompanyID),
			zap.String("email", q),
			zap.Error(err),
		)
		return c.JSON(http.StatusNotFound, pkg.ErrorResponse{
			Error:         "USER_NOT_FOUND",
			Message:       "Usuário não encontrado nesta organização",
			CorrelationID: scope.CorrelationID,
		})
	}
	userID := strings.TrimSpace(user.CodeUser)
	if userID == "" {
		userID = strings.TrimSpace(user.ID)
	}
	return c.JSON(http.StatusOK, map[string]any{
		"id":            userID,
		"codeUser":      user.CodeUser,
		"username":      user.Username,
		"email":         user.Email,
		"status":        user.Status,
		"emailVerified": user.EmailVerified,
	})
}

func (h *BillingHandlers) CancelBillingSubscriptionHandler(c echo.Context) error {
	id := c.Param("id")
	// Corte imediato é decisão de operação; o titular sempre agenda para o fim da vigência.
	immediate := strings.EqualFold(strings.TrimSpace(c.QueryParam("immediate")), "true")
	// Motivo opcional (cancelamento-motivo-contratos.md): só o objeto cancellationReason segue, sem
	// validação aqui (quem valida é o ms-billing). Sem ele, o caminho de sempre, sem corpo.
	reason, ok, respErr := cancellationReasonFromBody(c)
	if !ok {
		return respErr
	}
	if reason != nil {
		return h.cancelWithReason(c, id, immediate, reason)
	}
	return h.proxy(c, http.StatusOK, func(ctx echo.Context, scope port.BillingScope) (json.RawMessage, error) {
		return h.billing.CancelSubscription(ctx.Request().Context(), scope, id, immediate && scope.Admin)
	})
}

func (h *BillingHandlers) ReactivateBillingSubscriptionHandler(c echo.Context) error {
	id := c.Param("id")
	// Corpo opcional: cardDebitConsent, em cartão (contrato C2 §7.1). Sem corpo, igual a antes.
	var body any
	if c.Request().ContentLength > 0 {
		parsed, err := bindBillingJSON(c)
		if err != nil || c.Response().Committed {
			return err
		}
		stampConsentOrigin(c, parsed)
		body = parsed
	}
	return h.proxyWithPayerCountry(c, http.StatusOK, func(ctx echo.Context, scope port.BillingScope) (json.RawMessage, error) {
		return h.billing.ReactivateSubscription(ctx.Request().Context(), scope, id, body)
	})
}

func (h *BillingHandlers) PreviewBillingPlanChangeHandler(c echo.Context) error {
	id := c.Param("id")
	query := billingListQuery(c, "planCode", "interval")
	return h.proxyWithPayerCountry(c, http.StatusOK, func(ctx echo.Context, scope port.BillingScope) (json.RawMessage, error) {
		return h.billing.PreviewPlanChange(ctx.Request().Context(), scope, id, query)
	})
}

func (h *BillingHandlers) ChangeBillingPlanHandler(c echo.Context) error {
	body, err := bindBillingJSON(c)
	if err != nil {
		return err
	}
	if c.Response().Committed {
		return nil
	}
	id := c.Param("id")
	stampConsentOrigin(c, body)
	scope, ok, respErr := h.guard(c)
	if !ok {
		return respErr
	}
	claims := middlewarePkg.GetClaimsFromContext(c)
	// Mesma regra do subscribe: quem só opera a organização não troca plano de ninguém.
	if claims != nil && pkg.HasAnyRole(claims.Roles, "MANAGER") && !pkg.HasAnyRole(claims.Roles, "ADMIN", "SYSTEM") {
		return handleError(c, pkg.NewAppError(
			"BILLING_PAYER_OPS",
			"Quem opera a organização não troca de plano",
			http.StatusForbidden,
		), scope.CorrelationID)
	}
	if ok, respErr := h.attachPayerCountry(c, &scope); !ok {
		return respErr
	}
	result, callErr := h.billing.ChangePlan(c.Request().Context(), scope, id, body)
	if callErr != nil {
		return handleError(c, callErr, scope.CorrelationID)
	}
	return writeRaw(c, http.StatusOK, result)
}

func (h *BillingHandlers) ClearBillingScheduledChangeHandler(c echo.Context) error {
	id := c.Param("id")
	return h.proxy(c, http.StatusOK, func(ctx echo.Context, scope port.BillingScope) (json.RawMessage, error) {
		return h.billing.ClearScheduledChange(ctx.Request().Context(), scope, id)
	})
}

func (h *BillingHandlers) ListBillingInvoicesHandler(c echo.Context) error {
	query := billingListQuery(c, "page", "size", "status", "paymentMethod", "payerUserId", "from", "to", "q")
	return h.proxy(c, http.StatusOK, func(ctx echo.Context, scope port.BillingScope) (json.RawMessage, error) {
		resolved := h.resolvePayerQuery(ctx, scope, query)
		raw, err := h.billing.ListInvoices(ctx.Request().Context(), scope, resolved)
		if err != nil {
			return nil, err
		}
		if !scope.Admin {
			return raw, nil
		}
		return h.enrichBillingPage(ctx, scope, raw, "payerUserId"), nil
	})
}

func (h *BillingHandlers) ListBillingEntitlementsHandler(c echo.Context) error {
	query := billingListQuery(c, "page", "size", "status", "planCode", "userId", "q", "hasPlan")
	return h.proxy(c, http.StatusOK, func(ctx echo.Context, scope port.BillingScope) (json.RawMessage, error) {
		if !scope.Admin {
			return nil, pkg.NewAppError("FORBIDDEN", "Somente quem opera a organização lista entitlements.", http.StatusForbidden)
		}
		resolved := h.resolvePayerQuery(ctx, scope, query)
		raw, err := h.billing.ListEntitlements(ctx.Request().Context(), scope, resolved)
		if err != nil {
			return nil, err
		}
		return h.enrichBillingPage(ctx, scope, raw, "userId"), nil
	})
}

func (h *BillingHandlers) GetBillingInvoiceHandler(c echo.Context) error {
	id := c.Param("id")
	return h.proxy(c, http.StatusOK, func(ctx echo.Context, scope port.BillingScope) (json.RawMessage, error) {
		return h.billing.GetInvoice(ctx.Request().Context(), scope, id)
	})
}

func (h *BillingHandlers) AsaasWebhookHandler(c echo.Context) error {
	correlationID := middlewarePkg.GetCorrelationID(c)
	if c.QueryString() != "" {
		return c.JSON(http.StatusUnauthorized, pkg.ErrorResponse{
			Error:         "UNAUTHORIZED",
			Message:       "query string recusada no webhook",
			CorrelationID: correlationID,
		})
	}
	token := strings.TrimSpace(c.Request().Header.Get("asaas-access-token"))
	if token == "" {
		return c.JSON(http.StatusUnauthorized, pkg.ErrorResponse{
			Error:         "UNAUTHORIZED",
			Message:       "webhook token inválido",
			CorrelationID: correlationID,
		})
	}
	if c.Request().ContentLength > asaasWebhookMaxBytes {
		return c.JSON(http.StatusRequestEntityTooLarge, pkg.ErrorResponse{
			Error:         "PAYLOAD_TOO_LARGE",
			Message:       "body excede o teto",
			CorrelationID: correlationID,
		})
	}
	body, err := io.ReadAll(io.LimitReader(c.Request().Body, asaasWebhookMaxBytes+1))
	if err != nil {
		return c.JSON(http.StatusBadRequest, pkg.ErrorResponse{
			Error:         "BAD_REQUEST",
			Message:       "body inválido",
			CorrelationID: correlationID,
		})
	}
	if len(body) > asaasWebhookMaxBytes {
		return c.JSON(http.StatusRequestEntityTooLarge, pkg.ErrorResponse{
			Error:         "PAYLOAD_TOO_LARGE",
			Message:       "body excede o teto",
			CorrelationID: correlationID,
		})
	}
	if h.billing == nil {
		return c.JSON(http.StatusBadGateway, pkg.ErrorResponse{
			Error:         "GATEWAY_UNAVAILABLE",
			Message:       "Billing indisponível",
			CorrelationID: correlationID,
		})
	}
	result, status, callErr := h.billing.ForwardAsaasWebhook(c.Request().Context(), token, body)
	if callErr != nil {
		if httpErr, ok := callErr.(*pkg.AppError); ok {
			return c.JSON(httpErr.StatusCode, httpErr.WithTraceID(correlationID).ToResponse())
		}
		return handleError(c, callErr, correlationID)
	}
	if status == 0 {
		status = http.StatusOK
	}
	return writeRaw(c, status, result)
}

// companyRefPattern: public_slug ou company_id (S1c §2). Nada além de letra, dígito, "-" e "_".
var companyRefPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func (h *BillingHandlers) StripeWebhookHandler(c echo.Context) error {
	correlationID := middlewarePkg.GetCorrelationID(c)
	// S1c §2: /webhooks/stripe/:companyRef é o destino por company (slug ou id). Vazio = rota antiga.
	companyRef := strings.TrimSpace(c.Param("companyRef"))
	if companyRef != "" && !companyRefPattern.MatchString(companyRef) {
		return c.JSON(http.StatusNotFound, pkg.ErrorResponse{
			Error:         "NOT_FOUND",
			Message:       "destino de webhook desconhecido",
			CorrelationID: correlationID,
		})
	}
	if c.QueryString() != "" {
		return c.JSON(http.StatusUnauthorized, pkg.ErrorResponse{
			Error:         "UNAUTHORIZED",
			Message:       "query string recusada no webhook",
			CorrelationID: correlationID,
		})
	}
	token := strings.TrimSpace(c.Request().Header.Get("stripe-signature"))
	if token == "" {
		token = strings.TrimSpace(c.Request().Header.Get("x-webhook-token"))
	}
	if token == "" {
		return c.JSON(http.StatusUnauthorized, pkg.ErrorResponse{
			Error:         "UNAUTHORIZED",
			Message:       "webhook token/signature inválido",
			CorrelationID: correlationID,
		})
	}
	if c.Request().ContentLength > asaasWebhookMaxBytes {
		return c.JSON(http.StatusRequestEntityTooLarge, pkg.ErrorResponse{
			Error:         "PAYLOAD_TOO_LARGE",
			Message:       "body excede o teto",
			CorrelationID: correlationID,
		})
	}
	body, err := io.ReadAll(io.LimitReader(c.Request().Body, asaasWebhookMaxBytes+1))
	if err != nil {
		return c.JSON(http.StatusBadRequest, pkg.ErrorResponse{
			Error:         "BAD_REQUEST",
			Message:       "body inválido",
			CorrelationID: correlationID,
		})
	}
	if len(body) > asaasWebhookMaxBytes {
		return c.JSON(http.StatusRequestEntityTooLarge, pkg.ErrorResponse{
			Error:         "PAYLOAD_TOO_LARGE",
			Message:       "body excede o teto",
			CorrelationID: correlationID,
		})
	}
	if h.billing == nil {
		return c.JSON(http.StatusBadGateway, pkg.ErrorResponse{
			Error:         "GATEWAY_UNAVAILABLE",
			Message:       "Billing indisponível",
			CorrelationID: correlationID,
		})
	}
	result, status, callErr := h.billing.ForwardStripeWebhook(c.Request().Context(), companyRef, token, body)
	if callErr != nil {
		if httpErr, ok := callErr.(*pkg.AppError); ok {
			return c.JSON(httpErr.StatusCode, httpErr.WithTraceID(correlationID).ToResponse())
		}
		return handleError(c, callErr, correlationID)
	}
	if status == 0 {
		status = http.StatusOK
	}
	return writeRaw(c, status, result)
}

func (h *BillingHandlers) proxy(c echo.Context, status int, fn func(echo.Context, port.BillingScope) (json.RawMessage, error)) error {
	scope, ok, respErr := h.guard(c)
	if !ok {
		return respErr
	}
	result, err := fn(c, scope)
	if err != nil {
		return handleError(c, err, scope.CorrelationID)
	}
	return writeRaw(c, status, result)
}

// proxyWithPayerCountry é o proxy das rotas em que o país da conta decide a forma de pagar.
func (h *BillingHandlers) proxyWithPayerCountry(c echo.Context, status int, fn func(echo.Context, port.BillingScope) (json.RawMessage, error)) error {
	scope, ok, respErr := h.guard(c)
	if !ok {
		return respErr
	}
	if ok, respErr := h.attachPayerCountry(c, &scope); !ok {
		return respErr
	}
	result, err := fn(c, scope)
	if err != nil {
		return handleError(c, err, scope.CorrelationID)
	}
	return writeRaw(c, status, result)
}

// attachPayerCountry põe em scope.PayerCountry o país da conta lido no ms-user (com o cache Redis),
// pelo code_user do JWT. O X-Payer-Country do navegador é descartado. Sem país (null) = BR. Sem
// conseguir ler: 503 PAYER_COUNTRY_UNAVAILABLE e o ms-billing não é chamado (não cobrar sem saber o país).
// ok=false: a resposta já foi escrita (c.JSON devolve nil), e quem chama só retorna err.
func (h *BillingHandlers) attachPayerCountry(c echo.Context, scope *port.BillingScope) (bool, error) {
	c.Request().Header.Del(payerCountryHeader)
	if h.users == nil {
		return false, payerCountryUnavailable(c, scope.CorrelationID)
	}
	user, err := h.users.GetUserByCodeUser(
		c.Request().Context(),
		middlewarePkg.GetUserIDFromContext(c),
		middlewarePkg.GetTokenFromContext(c),
		middlewarePkg.GetTenantId(c),
		scope.CorrelationID,
	)
	if err != nil {
		h.logger.Warn("país da conta indisponível; cobrança não enviada ao ms-billing",
			zap.String("correlationId", scope.CorrelationID),
			zap.String("companyId", scope.CompanyID),
			zap.Error(err),
		)
		return false, payerCountryUnavailable(c, scope.CorrelationID)
	}
	scope.PayerCountry = payerCountryOf(user.CountryCode)
	return true, nil
}

const payerCountryHeader = "X-Payer-Country"

// payerCountryNeedsDocument: só conta do Brasil (ou sem país, que conta como BR) precisa de CPF/CNPJ para assinar.
func payerCountryNeedsDocument(country string) bool {
	c := strings.ToUpper(strings.TrimSpace(country))
	return c == "" || c == "BR"
}

// payerCountryOf: país do ms-user em maiúsculas; null ou vazio = BR (regra atual).
func payerCountryOf(country *string) string {
	if country == nil || strings.TrimSpace(*country) == "" {
		return "BR"
	}
	return strings.ToUpper(strings.TrimSpace(*country))
}

func payerCountryUnavailable(c echo.Context, correlationID string) error {
	return c.JSON(http.StatusServiceUnavailable, pkg.ErrorResponse{
		Error:         "PAYER_COUNTRY_UNAVAILABLE",
		Message:       "Não foi possível confirmar o país da sua conta. Tente de novo em instantes.",
		CorrelationID: correlationID,
	})
}

// guard monta o escopo do billing. ok=false: a resposta de erro já foi escrita (c.JSON devolve nil
// em sucesso, por isso o retorno de erro sozinho não basta) e quem chama retorna respErr sem chamar o billing.
func (h *BillingHandlers) guard(c echo.Context) (scope port.BillingScope, ok bool, respErr error) {
	correlationID := middlewarePkg.GetCorrelationID(c)
	if h.billing == nil {
		return port.BillingScope{}, false, c.JSON(http.StatusServiceUnavailable, pkg.ErrorResponse{
			Error:         "SERVICE_UNAVAILABLE",
			Message:       "Billing indisponível",
			CorrelationID: correlationID,
		})
	}
	claims := middlewarePkg.GetClaimsFromContext(c)
	companyID := port.CompanyIDFromContext(c.Request().Context())
	if companyID == "" {
		return port.BillingScope{}, false, c.JSON(http.StatusBadRequest, pkg.ErrorResponse{
			Error:         "MISSING_TENANT",
			Message:       "company do token JWT é obrigatória",
			CorrelationID: correlationID,
		})
	}
	userID := ""
	admin := false
	if claims != nil {
		userID = strings.TrimSpace(claims.UserID)
		if userID == "" {
			userID = strings.TrimSpace(claims.Sub)
		}
		admin = middlewarePkg.IsBillingOrgCaller(claims)
	}
	if userID == "" {
		return port.BillingScope{}, false, c.JSON(http.StatusBadRequest, pkg.ErrorResponse{
			Error:         "BAD_REQUEST",
			Message:       "userId do token JWT é obrigatório",
			CorrelationID: correlationID,
		})
	}
	if token := middlewarePkg.GetTokenFromContext(c); token != "" {
		ctx := port.WithBearerToken(c.Request().Context(), token)
		c.SetRequest(c.Request().WithContext(ctx))
	}
	return port.BillingScope{
		CompanyID:      companyID,
		UserID:         userID,
		CorrelationID:  correlationID,
		Admin:          admin,
		IdempotencyKey: strings.TrimSpace(c.Request().Header.Get("Idempotency-Key")),
	}, true, nil
}

func bindBillingJSON(c echo.Context) (map[string]any, error) {
	correlationID := middlewarePkg.GetCorrelationID(c)
	body := map[string]any{}
	if err := c.Bind(&body); err != nil {
		return nil, c.JSON(http.StatusBadRequest, pkg.ErrorResponse{
			Error:         "BAD_REQUEST",
			Message:       "Payload inválido",
			CorrelationID: correlationID,
		})
	}
	if containsCardData(body) {
		return nil, c.JSON(http.StatusUnprocessableEntity, pkg.ErrorResponse{
			Error:         "PAYMENT_METHOD_UNSUPPORTED",
			Message:       "PAN/CVV não são aceitos",
			CorrelationID: correlationID,
		})
	}
	// IP nunca vem do corpo (contrato C2 §9): só o que a conexão diz.
	delete(body, "remoteIp")
	method := strings.ToLower(strings.TrimSpace(stringifyJSON(body["paymentMethod"])))
	if method == "credit_card" || method == "creditcard" {
		body["paymentMethod"] = "credit_card"
		token := strings.TrimSpace(stringifyJSON(body["creditCardToken"]))
		if token != "" {
			body["creditCardToken"] = token
			if remote := clientRemoteIP(c); remote != "" {
				body["remoteIp"] = remote
			}
		} else {
			delete(body, "creditCardToken")
		}
	}
	return body, nil
}

// stampConsentOrigin grava no corpo a origem do aceite de débito no cartão (IP e dispositivo da conexão que
// aceitou agora), e só quando há aceite. Nunca vale o que o navegador mandar no corpo: o billing trunca o IP.
func stampConsentOrigin(c echo.Context, body map[string]any) {
	delete(body, "ipAddress")
	delete(body, "userAgent")
	if body["cardDebitConsent"] == nil {
		return
	}
	if ip := clientip.FromRequest(c.Request()); ip != "" {
		body["ipAddress"] = ip
	}
	if ua := strings.TrimSpace(c.Request().UserAgent()); ua != "" {
		body["userAgent"] = ua
	}
}

// clientRemoteIP é o IP real do visitante (contrato C2 §9 e §11). O primeiro item de
// X-Forwarded-For, usado antes, era controlado pelo cliente.
func clientRemoteIP(c echo.Context) string {
	return clientip.FromRequest(c.Request())
}

func (h *BillingHandlers) attachPayerProfile(c echo.Context, body map[string]any, scope port.BillingScope) error {
	if body == nil {
		return nil
	}
	clientDoc := digitsOnly(stringifyJSON(body["payerCpfCnpj"]))
	delete(body, "payerName")
	delete(body, "payerEmail")
	delete(body, "payerCpfCnpj")
	if h.users == nil {
		return nil
	}
	codeUser := middlewarePkg.GetUserIDFromContext(c)
	user, err := h.users.GetUserByCodeUser(
		c.Request().Context(),
		codeUser,
		middlewarePkg.GetTokenFromContext(c),
		middlewarePkg.GetTenantId(c),
		scope.CorrelationID,
	)
	if err != nil {
		return err
	}
	name := strings.TrimSpace(user.Email)
	cpf := ""
	if user.PersonProfile != nil {
		cpf = digitsOnly(user.PersonProfile.CPF)
		if fullName := strings.TrimSpace(user.PersonProfile.FullName); fullName != "" {
			name = fullName
		}
	}
	// CPF/CNPJ é exigência do Brasil: conta de fora não informa nem grava documento; quem recusa a forma é o
	// ms-billing (422 PAYMENT_METHOD_NOT_AVAILABLE), antes de qualquer efeito no gateway.
	if (len(cpf) != 11 && len(cpf) != 14) && payerCountryNeedsDocument(scope.PayerCountry) {
		if err := h.firstWritePayerDocument(c, &user, clientDoc, scope); err != nil {
			return err
		}
		cpf = ""
		if user.PersonProfile != nil {
			cpf = digitsOnly(user.PersonProfile.CPF)
			if fullName := strings.TrimSpace(user.PersonProfile.FullName); fullName != "" {
				name = fullName
			}
		}
	}
	if name != "" {
		body["payerName"] = name
	}
	if email := strings.TrimSpace(user.Email); email != "" {
		body["payerEmail"] = email
	}
	if len(cpf) == 11 || len(cpf) == 14 {
		body["payerCpfCnpj"] = cpf
	}
	return nil
}

func (h *BillingHandlers) attachSessionSnapshot(c echo.Context, body map[string]any, claims *pkg.JWTClaims) {
	if body == nil {
		return
	}
	// IP e aparelho do corpo, e X-Public-IP, são ignorados: quem chama escolhe o que manda,
	// e o valor vira sinal antifraude (contrato C2 §9, exceção global da §11).
	delete(body, "ipAddress")
	delete(body, "deviceId")
	devID := strings.TrimSpace(c.Request().Header.Get("X-Device-Id"))
	if devID == "" && claims != nil {
		devID = strings.TrimSpace(claims.DeviceID)
	}
	if devID != "" {
		body["deviceId"] = devID
	}

	if _, exists := body["deviceName"]; !exists || stringifyJSON(body["deviceName"]) == "" {
		if devName := strings.TrimSpace(c.Request().Header.Get("X-Device-Name")); devName != "" {
			body["deviceName"] = devName
		}
	}

	if _, exists := body["deviceType"]; !exists || stringifyJSON(body["deviceType"]) == "" {
		if devType := strings.TrimSpace(c.Request().Header.Get("X-Device-Type")); devType != "" {
			body["deviceType"] = devType
		}
	}

	if ip := clientip.FromRequest(c.Request()); ip != "" {
		body["ipAddress"] = ip
	}

	if _, exists := body["userAgent"]; !exists || stringifyJSON(body["userAgent"]) == "" {
		if ua := strings.TrimSpace(c.Request().UserAgent()); ua != "" {
			body["userAgent"] = ua
		}
	}

	if _, exists := body["sessionId"]; !exists || stringifyJSON(body["sessionId"]) == "" {
		sessID := strings.TrimSpace(c.Request().Header.Get("X-Session-Id"))
		if sessID == "" && claims != nil {
			sessID = strings.TrimSpace(claims.JTI)
		}
		if sessID == "" && claims != nil {
			sessID = strings.TrimSpace(claims.DeviceID)
		}
		if sessID != "" {
			body["sessionId"] = sessID
		}
	}
}

func (h *BillingHandlers) firstWritePayerDocument(c echo.Context, user *appdto.MSUserResponseDTO, clientDoc string, scope port.BillingScope) error {
	if len(clientDoc) != 11 {
		return pkg.NewAppError("PAYER_DOCUMENT_MISSING", "Informe um CPF válido.", http.StatusUnprocessableEntity)
	}
	if !brazilianCPFValid(clientDoc) {
		return pkg.NewAppError("PAYER_DOCUMENT_INVALID", "Informe um CPF válido.", http.StatusUnprocessableEntity)
	}
	userID := strings.TrimSpace(user.ID)
	if userID == "" {
		return pkg.NewAppError("PAYER_DOCUMENT_MISSING", "Informe um CPF válido.", http.StatusUnprocessableEntity)
	}
	patched, err := h.users.PatchPersonDocument(
		port.WithTargetCompanyID(c.Request().Context(), strings.TrimSpace(user.CompanyID)),
		userID,
		clientDoc,
		middlewarePkg.GetTokenFromContext(c),
		middlewarePkg.GetTenantId(c),
		scope.CorrelationID,
	)
	if err != nil {
		return mapPersonDocumentError(err)
	}
	reloaded, reloadErr := h.users.GetUserByCodeUser(
		c.Request().Context(),
		middlewarePkg.GetUserIDFromContext(c),
		middlewarePkg.GetTokenFromContext(c),
		middlewarePkg.GetTenantId(c),
		scope.CorrelationID,
	)
	if reloadErr == nil {
		*user = reloaded
	} else {
		*user = patched
	}
	if user.PersonProfile == nil {
		user.PersonProfile = &appdto.PersonProfileDTO{}
	}
	if len(digitsOnly(user.PersonProfile.CPF)) != 11 {
		user.PersonProfile.CPF = clientDoc
	}
	return nil
}

func mapPersonDocumentError(err error) error {
	httpErr, ok := err.(*appdto.HTTPError)
	if !ok {
		return err
	}
	code := upstreamErrorCode(httpErr.Details)
	if code == "CPF_ALREADY_EXISTS" || (httpErr.Code == http.StatusConflict && strings.Contains(strings.ToUpper(httpErr.Details+" "+httpErr.Message), "CPF_ALREADY_EXISTS")) {
		return pkg.NewAppError("CPF_ALREADY_EXISTS", "Este CPF já está em uso nesta organização.", http.StatusConflict)
	}
	if code == "PAYER_DOCUMENT_INVALID" || httpErr.Code == http.StatusUnprocessableEntity {
		return pkg.NewAppError("PAYER_DOCUMENT_INVALID", "Informe um CPF válido.", http.StatusUnprocessableEntity)
	}
	if code == "PAYER_DOCUMENT_IMMUTABLE" {
		return pkg.NewAppError("PAYER_DOCUMENT_IMMUTABLE", "Documento do pagador já está cadastrado", http.StatusConflict)
	}
	return err
}

func brazilianCPFValid(digits string) bool {
	if len(digits) != 11 {
		return false
	}
	allSame := true
	for i := 1; i < 11; i++ {
		if digits[i] != digits[0] {
			allSame = false
			break
		}
	}
	if allSame {
		return false
	}
	sum := 0
	for i := 0; i < 9; i++ {
		sum += int(digits[i]-'0') * (10 - i)
	}
	rest := sum * 10 % 11
	if rest == 10 {
		rest = 0
	}
	if rest != int(digits[9]-'0') {
		return false
	}
	sum = 0
	for i := 0; i < 10; i++ {
		sum += int(digits[i]-'0') * (11 - i)
	}
	rest = sum * 10 % 11
	if rest == 10 {
		rest = 0
	}
	return rest == int(digits[10]-'0')
}

func digitsOnly(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func billingListQuery(c echo.Context, keys ...string) map[string]string {
	query := map[string]string{}
	for _, key := range keys {
		if value := strings.TrimSpace(c.QueryParam(key)); value != "" {
			query[key] = value
		}
	}
	return query
}

func (h *BillingHandlers) resolvePayerQuery(c echo.Context, scope port.BillingScope, query map[string]string) map[string]string {
	out := map[string]string{}
	for key, value := range query {
		out[key] = value
	}
	q := strings.TrimSpace(out["q"])
	if q == "" {
		return out
	}
	if looksLikeUUID(q) {
		if out["userId"] == "" {
			out["userId"] = q
		}
		if out["payerUserId"] == "" {
			out["payerUserId"] = q
		}
		return out
	}
	if strings.Contains(q, "@") && h.users != nil {
		user, err := h.users.GetByEmail(
			c.Request().Context(),
			q,
			middlewarePkg.GetTenantId(c),
			scope.CompanyID,
			scope.CorrelationID,
		)
		if err == nil {
			id := strings.TrimSpace(user.CodeUser)
			if id == "" {
				id = strings.TrimSpace(user.ID)
			}
			if id != "" {
				out["userId"] = id
				out["payerUserId"] = id
				delete(out, "q")
				return out
			}
		}
		out["userId"] = "00000000-0000-0000-0000-000000000000"
		out["payerUserId"] = "00000000-0000-0000-0000-000000000000"
		delete(out, "q")
	}
	return out
}

func (h *BillingHandlers) enrichBillingPage(c echo.Context, scope port.BillingScope, raw json.RawMessage, idField string) json.RawMessage {
	if h.users == nil || len(raw) == 0 {
		return raw
	}
	var page map[string]any
	if err := json.Unmarshal(raw, &page); err != nil {
		return raw
	}
	items, _ := page["items"].([]any)
	if len(items) == 0 {
		return raw
	}
	cache := map[string]payerProfile{}
	for _, item := range items {
		row, ok := item.(map[string]any)
		if !ok {
			continue
		}
		id := stringifyJSON(row[idField])
		if id == "" {
			continue
		}
		profile, found := cache[id]
		if !found {
			profile = h.lookupPayer(c, scope, id)
			cache[id] = profile
		}
		if profile.name != "" {
			row["payerName"] = profile.name
		}
		if profile.email != "" {
			row["payerEmail"] = profile.email
		}
	}
	encoded, err := json.Marshal(page)
	if err != nil {
		return raw
	}
	return encoded
}

type payerProfile struct {
	name  string
	email string
}

func (h *BillingHandlers) lookupPayer(c echo.Context, scope port.BillingScope, userID string) payerProfile {
	user, err := h.users.GetUserByCodeUser(
		c.Request().Context(),
		userID,
		middlewarePkg.GetTokenFromContext(c),
		middlewarePkg.GetTenantId(c),
		scope.CorrelationID,
	)
	if err != nil {
		return payerProfile{}
	}
	name := strings.TrimSpace(user.Email)
	if user.PersonProfile != nil {
		if fullName := strings.TrimSpace(user.PersonProfile.FullName); fullName != "" {
			name = fullName
		}
	}
	return payerProfile{name: name, email: strings.TrimSpace(user.Email)}
}

func looksLikeUUID(value string) bool {
	if len(value) != 36 {
		return false
	}
	for i, r := range value {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if r != '-' {
				return false
			}
			continue
		}
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') && (r < 'A' || r > 'F') {
			return false
		}
	}
	return true
}

func stringifyJSON(value any) string {
	if value == nil {
		return ""
	}
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case json.Number:
		return typed.String()
	default:
		return strings.TrimSpace(fmt.Sprint(typed))
	}
}

// Chaves de dado de cartão, normalizadas por normalizeBillingKey (contrato C2 §6.12). O
// token (creditCardToken) não está aqui: segue aceito neste caminho, e o billing recusa em
// company ligada.
var cardDataKeys = map[string]struct{}{
	"cardnumber": {}, "creditcardnumber": {}, "pan": {}, "cvv": {}, "cvc": {}, "ccv": {},
	"expirymonth": {}, "expiryyear": {}, "expirationdate": {}, "creditcardholderinfo": {},
}

// Dentro de um nó de cartão, estas chaves também são dado de cartão.
var cardNodeKeys = map[string]struct{}{"creditcard": {}, "card": {}}
var cardNodeDataKeys = map[string]struct{}{"number": {}, "holdername": {}, "expiry": {}, "expiration": {}}

func normalizeBillingKey(key string) string {
	return strings.NewReplacer("_", "", "-", "").Replace(strings.ToLower(strings.TrimSpace(key)))
}

func containsCardData(value any) bool {
	switch typed := value.(type) {
	case map[string]any:
		for key, nested := range typed {
			normalized := normalizeBillingKey(key)
			if _, card := cardDataKeys[normalized]; card {
				return true
			}
			if _, node := cardNodeKeys[normalized]; node && cardNodeHasData(nested) {
				return true
			}
			if containsCardData(nested) {
				return true
			}
		}
	case []any:
		for _, nested := range typed {
			if containsCardData(nested) {
				return true
			}
		}
	}
	return false
}

func cardNodeHasData(value any) bool {
	node, ok := value.(map[string]any)
	if !ok {
		return false
	}
	for key := range node {
		if _, data := cardNodeDataKeys[normalizeBillingKey(key)]; data {
			return true
		}
	}
	return false
}

func isAlphaUpper(v string) bool {
	for _, r := range v {
		if r < 'A' || r > 'Z' {
			return false
		}
	}
	return v != ""
}

// ListBillingSubscriptionItemsHandler é GET /core/billing/subscriptions/:id/items (complementos §9.4): só leitura,
// a própria pessoa ou o backoffice com billing:admin (o billing confere pelo JWT).
func (h *BillingHandlers) ListBillingSubscriptionItemsHandler(c echo.Context) error {
	reader, ok := h.billing.(port.BillingItemsReader)
	if !ok {
		return h.proxy(c, http.StatusOK, func(echo.Context, port.BillingScope) (json.RawMessage, error) {
			return nil, errBillingItemsUnavailable
		})
	}
	// O id vai para o caminho da chamada ao billing: só UUID passa (nada de "../" ou "?"), o resto é 404.
	parsed, err := uuid.Parse(strings.TrimSpace(c.Param("id")))
	if err != nil {
		return c.JSON(http.StatusNotFound, pkg.ErrorResponse{
			Error:         "NOT_FOUND",
			Message:       "Assinatura não encontrada",
			CorrelationID: middlewarePkg.GetCorrelationID(c),
		})
	}
	id := parsed.String()
	return h.proxy(c, http.StatusOK, func(ctx echo.Context, sc port.BillingScope) (json.RawMessage, error) {
		return reader.ListSubscriptionItems(ctx.Request().Context(), sc, id)
	})
}

var errBillingItemsUnavailable = pkg.NewAppError("SERVICE_UNAVAILABLE", "Billing indisponível", http.StatusServiceUnavailable)
