package http

import (
	"context"
	"net/http"

	middlewarePkg "github.com/keepguard/bff-core/internal/adapters/in/http/middleware"
	client "github.com/keepguard/bff-core/internal/application/port"
	outport "github.com/keepguard/bff-core/internal/application/port/out"
	"github.com/keepguard/bff-core/internal/infrastructure/clientip"
	"github.com/keepguard/bff-core/internal/infrastructure/config"
	"github.com/keepguard/bff-core/internal/infrastructure/logger"
	"github.com/keepguard/bff-core/internal/infrastructure/metrics"
	"github.com/keepguard/bff-core/internal/infrastructure/validation"
	"github.com/labstack/echo/v4"
	"github.com/redis/go-redis/v9"
	echoSwagger "github.com/swaggo/echo-swagger"
	"go.uber.org/zap"
)

// serverImpl representa o servidor HTTP
type serverImpl struct {
	echo          *echo.Echo
	config        *config.Config
	logger        logger.Logger
	metrics       *metrics.Metrics
	rateLimiter   *middlewarePkg.RateLimiterMiddleware
	jwt           *middlewarePkg.JWTMiddleware
	billingClient client.BillingClient
	billingMoney  *middlewarePkg.BillingMoneyGuard
}

func (s *serverImpl) WithBillingClient(client client.BillingClient) Server {
	s.billingClient = client
	return s
}

// WithBillingMoneyGuard liga a trava da escrita de Operador. Sem ela, toda escrita recusa.
func (s *serverImpl) WithBillingMoneyGuard(guard *middlewarePkg.BillingMoneyGuard) Server {
	s.billingMoney = guard
	return s
}

// NewServer cria um novo servidor HTTP
func NewServer(
	config *config.Config,
	logger logger.Logger,
	metrics *metrics.Metrics,
	rateLimiter *middlewarePkg.RateLimiterMiddleware,
	redisClient *redis.Client,
	companyClient client.CompanyClient,
	auditPublisher outport.EventPublisher,
) Server {
	e := echo.New()
	e.HideBanner = true
	e.HidePort = true
	e.IPExtractor = func(req *http.Request) string {
		if ip := clientip.FromRequest(req); ip != "" {
			return ip
		}
		return echo.ExtractIPFromRealIPHeader()(req)
	}

	// Middlewares
	zapLogger, _ := zap.NewDevelopment()
	middlewareInstance := middlewarePkg.NewMiddlewareWithMetrics(zapLogger, metrics)
	validator := validation.NewValidator()

	// Configura validador personalizado para o Echo
	e.Validator = middlewarePkg.NewCustomValidator()

	e.Use(middlewareInstance.RequestIDMiddleware())
	e.Use(middlewareInstance.CorrelationIDMiddleware())
	e.Use(middlewarePkg.AuditMiddleware(auditPublisher, "bff-core"))
	e.Use(middlewareInstance.RecoveryMiddleware())
	e.Use(middlewareInstance.LoggingMiddleware())
	e.Use(middlewarePkg.ValidationMiddleware(validator))
	e.Use(middlewareInstance.CORSMiddleware())
	e.Use(middlewareInstance.SecurityMiddleware())
	e.Use(middlewareInstance.MetricsMiddleware())
	e.Use(middlewareInstance.TimeoutMiddleware(config.Server.RequestTimeout))
	if companyClient != nil {
		e.Use(middlewarePkg.CompanyResolveMiddleware(companyClient))
	}

	return &serverImpl{
		echo:        e,
		config:      config,
		logger:      logger,
		metrics:     metrics,
		rateLimiter: rateLimiter,
		jwt:         middlewarePkg.NewJWTMiddlewareWithRedis(config.JWT.Secret, redisClient, zapLogger, jwksKeys(config.JWT.JWKSURL)...),
	}
}

// Start inicia o servidor
func (s *serverImpl) Start() error {
	return s.echo.Start(":" + s.config.Server.Port)
}

// Stop para o servidor
func (s *serverImpl) Stop(ctx context.Context) error {
	return s.echo.Shutdown(ctx)
}

// SetupRoutes configura as rotas da API com proteção de Rate Limit
func (s *serverImpl) SetupRoutes(handlers Handler) {
	// Health check
	s.echo.GET("/health", s.HealthHandler)

	// Swagger
	s.echo.GET("/swagger/*", echoSwagger.WrapHandler)

	// Cria o middleware de endpoint público
	publicEndpoint := middlewarePkg.NewPublicEndpoint()

	rl := s.rateLimiter
	rules := s.config.RateLimit.Rules

	// Register routes
	userGroup := s.echo.Group("/api/v1")

	billingRestricted := middlewarePkg.RequireBillingPlatformNotRestricted(s.billingClient)

	// ========================================================================
	// ROTAS PÚBLICAS - Registro de usuários e Documentos Legais com Rate Limit
	// ========================================================================
	userGroup.POST("/register/init", handlers.InitRegisterHandler, publicEndpoint.Middleware(), rl.Limit("register_init", rules.RegisterInit))
	userGroup.POST("/register/confirm", handlers.ConfirmRegisterHandler, publicEndpoint.Middleware(), rl.Limit("register_confirm", rules.RegisterConfirm))
	userGroup.POST("/register/resend", handlers.ResendRegisterTokenHandler, publicEndpoint.Middleware(), rl.Limit("register_resend", rules.RegisterResend))
	userGroup.GET("/consents/published", handlers.GetPublishedConsentsHandler, publicEndpoint.Middleware(), rl.Limit("consents", rules.Consents))
	userGroup.GET("/consents/type/:type/latest", handlers.GetLatestByTypeHandler, publicEndpoint.Middleware(), rl.Limit("consents", rules.Consents))

	// ========================================================================
	// ROTAS AUTENTICADAS - Perfil do usuário logado
	// ========================================================================
	userGroup.GET("/users/me", handlers.GetMeHandler, s.jwt.Middleware(), rl.Limit("users_me", rules.UsersMe))
	userGroup.POST("/user-consents/accept-batch", handlers.AcceptBatchHandler, s.jwt.Middleware(), rl.Limit("consents", rules.Consents))
	userGroup.GET("/core/connections/health", handlers.GetConnectionsHealthHandler,
		s.jwt.Middleware(),
		middlewarePkg.RequireOpsRead(),
		rl.Limit("connections_health", rules.ConnectionsHealth),
	)
	// /api/v1/core/audits é o path canônico (Traefik PathPrefix).
	// GET /api/v1/audits é legado: mesmo handler, mantido para o IngressRoute atual.
	// Depreciado no swagger; remoção exige front + Traefik (fora desta onda).
	auditRead := []echo.MiddlewareFunc{
		s.jwt.Middleware(),
		middlewarePkg.RequireAuditRead(),
		rl.Limit("audits", rules.Audits),
	}
	userGroup.GET("/core/audits", handlers.ListAuditsHandler, auditRead...)
	userGroup.GET("/core/audits/:eventId", handlers.GetAuditHandler, auditRead...)
	userGroup.GET("/audits", handlers.ListAuditsHandler, auditRead...)
	userGroup.GET("/audits/:eventId", handlers.GetAuditHandler, auditRead...)

	guardianRead := []echo.MiddlewareFunc{
		s.jwt.Middleware(),
		middlewarePkg.RequireGuardianRead(),
		rl.Limit("guardian", rules.Guardian),
	}
	guardianWrite := []echo.MiddlewareFunc{
		s.jwt.Middleware(),
		middlewarePkg.RequireGuardianWrite(),
		billingRestricted,
		rl.Limit("guardian", rules.Guardian),
	}
	userGroup.GET("/core/guardian/incidents", handlers.ListGuardianIncidentsHandler, guardianRead...)
	userGroup.GET("/core/guardian/incidents/:id", handlers.GetGuardianIncidentHandler, guardianRead...)
	userGroup.GET("/core/guardian/alert-recipients", handlers.ListGuardianRecipientsHandler, guardianRead...)
	userGroup.POST("/core/guardian/incidents/:id/actions", handlers.ExecuteGuardianActionHandler, guardianWrite...)
	userGroup.PUT("/core/guardian/alert-recipients", handlers.UpsertGuardianRecipientHandler, guardianWrite...)
	userGroup.PATCH("/core/guardian/alert-recipients/:id", handlers.PatchGuardianRecipientHandler, guardianWrite...)

	oauthRead := []echo.MiddlewareFunc{
		s.jwt.Middleware(),
		middlewarePkg.RequireOAuthRead(),
		// Sem regra oauth em cfg.RateLimit: mantém o teto numérico de guardian e a chave Redis/métrica atuais.
		rl.Limit("guardian", rules.Guardian),
	}
	oauthWrite := []echo.MiddlewareFunc{
		s.jwt.Middleware(),
		middlewarePkg.RequireOAuthWrite(),
		billingRestricted,
		rl.Limit("guardian", rules.Guardian),
	}
	userGroup.GET("/core/oauth/clients", handlers.ListOAuthClientsHandler, oauthRead...)
	userGroup.GET("/core/oauth/clients/service-roles", handlers.ListOAuthServiceRolesHandler, oauthRead...)
	userGroup.GET("/core/oauth/clients/:id", handlers.GetOAuthClientHandler, oauthRead...)
	userGroup.POST("/core/oauth/clients", handlers.CreateOAuthClientHandler, oauthWrite...)
	userGroup.PUT("/core/oauth/clients/:id", handlers.UpdateOAuthClientHandler, oauthWrite...)
	userGroup.POST("/core/oauth/clients/:id/block", handlers.BlockOAuthClientHandler, oauthWrite...)
	userGroup.POST("/core/oauth/clients/:id/unblock", handlers.UnblockOAuthClientHandler, oauthWrite...)
	userGroup.POST("/core/oauth/clients/:id/rotate-secret", handlers.RotateOAuthClientSecretHandler, oauthWrite...)
	userGroup.DELETE("/core/oauth/clients/:id", handlers.DeleteOAuthClientHandler, oauthWrite...)

	collectorRead := []echo.MiddlewareFunc{
		s.jwt.Middleware(),
		middlewarePkg.RequireCollectorRead(),
		rl.Limit("collector", rules.Collector),
	}
	collectorWrite := []echo.MiddlewareFunc{
		s.jwt.Middleware(),
		middlewarePkg.RequireCollectorWrite(),
		billingRestricted,
		rl.Limit("collector", rules.Collector),
	}
	userGroup.GET("/core/collector/agents", handlers.ListCollectorAgentsHandler, collectorRead...)
	userGroup.GET("/core/collector/agents/bulk-operations/active", handlers.GetCollectorActiveBulkOperationHandler, collectorRead...)
	userGroup.GET("/core/collector/agents/bulk-operations/:id", handlers.GetCollectorBulkOperationHandler, collectorRead...)
	userGroup.GET("/core/collector/agents/:id", handlers.GetCollectorAgentHandler, collectorRead...)
	userGroup.GET("/core/collector/agents/:id/executions", handlers.ListCollectorAgentExecutionsHandler, collectorRead...)
	userGroup.GET("/core/collector/executions/:executionId/payloads", handlers.GetCollectorExecutionPayloadsHandler, collectorRead...)
	userGroup.GET("/core/collector/data-sources", handlers.ListCollectorDataSourcesHandler, collectorRead...)
	userGroup.GET("/core/collector/data-sources/:id", handlers.GetCollectorDataSourceHandler, collectorRead...)
	userGroup.GET("/core/collector/incidents", handlers.ListCollectorIncidentsHandler, collectorRead...)
	userGroup.GET("/core/collector/agents/:id/incidents", handlers.ListCollectorAgentIncidentsHandler, collectorRead...)
	userGroup.GET("/core/collector/incidents/:id/suggestion", handlers.GetCollectorIncidentSuggestionHandler, collectorRead...)

	userGroup.POST("/core/collector/agents", handlers.CreateCollectorAgentHandler, collectorWrite...)
	userGroup.POST("/core/collector/agents/bulk", handlers.BulkCollectorAgentsHandler, collectorWrite...)
	userGroup.PUT("/core/collector/agents/:id", handlers.UpdateCollectorAgentHandler, collectorWrite...)
	userGroup.POST("/core/collector/agents/:id/enable", handlers.EnableCollectorAgentHandler, collectorWrite...)
	userGroup.POST("/core/collector/agents/:id/disable", handlers.DisableCollectorAgentHandler, collectorWrite...)
	userGroup.POST("/core/collector/agents/:id/test", handlers.TestCollectorAgentHandler, collectorWrite...)
	userGroup.POST("/core/collector/agents/:id/run", handlers.RunCollectorAgentHandler, collectorWrite...)
	userGroup.DELETE("/core/collector/agents/:id", handlers.DeleteCollectorAgentHandler, collectorWrite...)
	userGroup.POST("/core/collector/data-sources", handlers.CreateCollectorDataSourceHandler, collectorWrite...)
	userGroup.PUT("/core/collector/data-sources/:id", handlers.UpdateCollectorDataSourceHandler, collectorWrite...)
	userGroup.POST("/core/collector/data-sources/:id/enable", handlers.EnableCollectorDataSourceHandler, collectorWrite...)
	userGroup.POST("/core/collector/data-sources/:id/disable", handlers.DisableCollectorDataSourceHandler, collectorWrite...)
	userGroup.POST("/core/collector/data-sources/:id/propagate", handlers.PropagateCollectorDataSourceHandler, collectorWrite...)
	userGroup.DELETE("/core/collector/data-sources/:id", handlers.DeleteCollectorDataSourceHandler, collectorWrite...)
	userGroup.POST("/core/collector/incidents/:id/acknowledge", handlers.AcknowledgeCollectorIncidentHandler, collectorWrite...)
	userGroup.POST("/core/collector/incidents/:id/resolve", handlers.ResolveCollectorIncidentHandler, collectorWrite...)
	userGroup.POST("/core/collector/incidents/:id/apply-successor", handlers.ApplyCollectorIncidentSuccessorHandler, collectorWrite...)

	knowledgeAdmin := []echo.MiddlewareFunc{
		s.jwt.Middleware(),
		middlewarePkg.RequireKnowledgeRead(),
		rl.Limit("knowledge", rules.Knowledge),
	}
	userGroup.POST("/core/knowledge/ask", handlers.AskKnowledgeHandler, knowledgeAdmin...)

	llmRead := []echo.MiddlewareFunc{
		s.jwt.Middleware(),
		middlewarePkg.RequireLlmRead(),
		rl.Limit("llm", rules.Llm),
	}
	llmWrite := []echo.MiddlewareFunc{
		s.jwt.Middleware(),
		middlewarePkg.RequireLlmWrite(),
		billingRestricted,
		rl.Limit("llm", rules.Llm),
	}
	userGroup.GET("/core/llm/providers", handlers.ListLlmProvidersHandler, llmRead...)
	userGroup.POST("/core/llm/providers", handlers.CreateLlmProviderHandler, llmWrite...)
	userGroup.PATCH("/core/llm/providers/:id", handlers.UpdateLlmProviderHandler, llmWrite...)
	userGroup.POST("/core/llm/providers/:id/enable", handlers.EnableLlmProviderHandler, llmWrite...)
	userGroup.POST("/core/llm/providers/:id/disable", handlers.DisableLlmProviderHandler, llmWrite...)
	userGroup.POST("/core/llm/providers/:id/default", handlers.SetLlmProviderDefaultHandler, llmWrite...)
	userGroup.POST("/core/llm/complete", handlers.CompleteLlmHandler, llmWrite...)
	userGroup.GET("/core/llm/usage", handlers.ListLlmUsageHandler, llmRead...)
	userGroup.GET("/core/llm/usage/:id", handlers.GetLlmUsageHandler, llmRead...)
	userGroup.GET("/core/llm/alert-rules", handlers.ListLlmAlertRulesHandler, llmRead...)
	userGroup.POST("/core/llm/alert-rules", handlers.CreateLlmAlertRuleHandler, llmWrite...)
	userGroup.PATCH("/core/llm/alert-rules/:id", handlers.UpdateLlmAlertRuleHandler, llmWrite...)
	userGroup.POST("/core/llm/alert-rules/:id/enable", handlers.EnableLlmAlertRuleHandler, llmWrite...)
	userGroup.POST("/core/llm/alert-rules/:id/disable", handlers.DisableLlmAlertRuleHandler, llmWrite...)
	userGroup.GET("/core/llm/alert-firings", handlers.ListLlmAlertFiringsHandler, llmRead...)

	billingRead := []echo.MiddlewareFunc{
		s.jwt.Middleware(),
		middlewarePkg.RequireBillingRead(),
		rl.Limit("billing", rules.Billing),
	}
	billingOrgRead := []echo.MiddlewareFunc{
		s.jwt.Middleware(),
		middlewarePkg.RequireBillingOrgRead(),
		rl.Limit("billing", rules.Billing),
	}
	billingWrite := []echo.MiddlewareFunc{
		s.jwt.Middleware(),
		middlewarePkg.RequireBillingWrite(),
		rl.Limit("billing", rules.Billing),
	}
	userGroup.GET("/core/billing/entitlement", handlers.GetBillingEntitlementHandler, billingRead...)
	userGroup.GET("/core/billing/plans", handlers.ListBillingPlansHandler, billingRead...)
	userGroup.POST("/core/billing/plans", handlers.CreateBillingPlanHandler, billingWrite...)
	userGroup.PATCH("/core/billing/plans/:code", handlers.PatchBillingPlanHandler, billingWrite...)
	userGroup.DELETE("/core/billing/plans/:code", handlers.DeleteBillingPlanHandler, billingWrite...)
	userGroup.GET("/core/billing/gateway-account", handlers.GetBillingGatewayAccountHandler, billingOrgRead...)
	userGroup.PUT("/core/billing/gateway-account", handlers.PutBillingGatewayAccountHandler, billingWrite...)
	userGroup.GET("/core/billing/gateway-accounts", handlers.ListBillingGatewayAccountsHandler, billingOrgRead...)
	userGroup.PUT("/core/billing/gateway-accounts/:gateway", handlers.PutBillingGatewayAccountByGatewayHandler, billingWrite...)
	userGroup.POST("/core/billing/gateway-accounts/:gateway/primary", handlers.SetPrimaryBillingGatewayHandler, billingWrite...)
	userGroup.GET("/core/billing/subscription", handlers.GetBillingSubscriptionHandler, billingRead...)
	userGroup.POST("/core/billing/subscriptions", handlers.CreateBillingSubscriptionHandler, billingRead...)
	userGroup.POST("/core/billing/subscriptions/grant-lifetime", handlers.GrantLifetimeBillingSubscriptionHandler, billingWrite...)
	userGroup.POST("/core/billing/subscriptions/:id/cancel", handlers.CancelBillingSubscriptionHandler, billingRead...)
	userGroup.POST("/core/billing/subscriptions/:id/reactivate", handlers.ReactivateBillingSubscriptionHandler, billingRead...)
	userGroup.GET("/core/billing/subscriptions/:id/change-preview", handlers.PreviewBillingPlanChangeHandler, billingRead...)
	// Complementos (§9.4): itens da assinatura, só leitura.
	userGroup.GET("/core/billing/subscriptions/:id/items", handlers.ListBillingSubscriptionItemsHandler, billingRead...)
	userGroup.POST("/core/billing/subscriptions/:id/change-plan", handlers.ChangeBillingPlanHandler, billingRead...)
	userGroup.DELETE("/core/billing/subscriptions/:id/scheduled-change", handlers.ClearBillingScheduledChangeHandler, billingRead...)
	userGroup.GET("/core/billing/invoices", handlers.ListBillingInvoicesHandler, billingRead...)
	userGroup.GET("/core/billing/invoices/:id", handlers.GetBillingInvoiceHandler, billingRead...)
	userGroup.GET("/core/billing/entitlements", handlers.ListBillingEntitlementsHandler, billingOrgRead...)
	userGroup.GET("/core/billing/users/lookup", handlers.LookupBillingUserHandler, billingOrgRead...)
	// Stripe S0a §6: leituras da própria pessoa, mesmo nível de GET /subscription.
	userGroup.GET("/core/billing/payment-options", handlers.GetBillingPaymentOptionsHandler, billingRead...)
	userGroup.GET("/core/billing/lock-state", handlers.GetBillingLockStateHandler, billingRead...)
	// Cobrança, fase C3 (contrato C2 §3 e §6.12).
	billingOperatorRead := []echo.MiddlewareFunc{
		s.jwt.Middleware(),
		middlewarePkg.RequireBillingAdmin(),
		rl.Limit("billing", rules.Billing),
	}
	// billingMoney: toda rota nova de escrita de Operador. A lista de companies começa
	// vazia, e cada rota aqui precisa de teste em billing_money_routes_test.go (K7).
	billingMoney := append(append([]echo.MiddlewareFunc{s.jwt.Middleware()}, s.billingMoney.Chain()...), rl.Limit("billing", rules.Billing))
	userGroup.GET("/core/billing/credits", handlers.GetBillingCreditsHandler, billingRead...)
	userGroup.DELETE("/core/billing/subscriptions/:id/card", handlers.RemoveBillingCardHandler, billingRead...)
	// S2.3: trocar cartão pela página do Stripe. Só o pagador (a regra é do billing), Idempotency-Key repassada.
	userGroup.POST("/core/billing/subscriptions/:id/card/setup", handlers.CreateBillingCardSetupHandler, billingRead...)
	userGroup.GET("/core/billing/billing-settings", handlers.GetBillingSettingsHandler, append(append([]echo.MiddlewareFunc{}, billingOperatorRead...), s.billingMoney.ExposeCoreWriteState())...)
	userGroup.GET("/core/billing/billing-reviews", handlers.ListBillingReviewsHandler, billingOperatorRead...)
	userGroup.GET("/core/billing/invoices/:id/refund-preview", handlers.GetBillingRefundPreviewHandler, billingOperatorRead...)
	userGroup.GET("/core/billing/invoices/:id/refunds", handlers.ListBillingRefundsHandler, billingOperatorRead...)
	userGroup.GET("/core/billing/billing-accounts/:userId", handlers.GetBillingAccountHandler, billingOperatorRead...)
	userGroup.POST("/core/billing/credits", handlers.GrantBillingCreditHandler, billingMoney...)
	userGroup.POST("/core/billing/credits/:id/reverse", handlers.ReverseBillingCreditHandler, billingMoney...)
	userGroup.POST("/core/billing/invoices/:id/refunds", handlers.RefundBillingInvoiceHandler, billingMoney...)
	userGroup.POST("/core/billing/entitlements/:userId/release-restriction", handlers.ReleaseBillingRestrictionHandler, billingMoney...)
	userGroup.PUT("/core/billing/billing-settings", handlers.PutBillingSettingsHandler, billingMoney...)
	userGroup.POST("/core/billing/test-accounts", handlers.AddBillingTestAccountHandler, billingMoney...)
	userGroup.DELETE("/core/billing/test-accounts", handlers.RemoveBillingTestAccountHandler, billingMoney...)
	userGroup.POST("/core/billing/billing-reviews/:id/resolve", handlers.ResolveBillingReviewHandler, billingMoney...)
	userGroup.POST("/core/billing/webhooks/asaas", handlers.AsaasWebhookHandler, publicEndpoint.Middleware(), rl.Limit("asaas_webhook", rules.AsaasWebhook))
	userGroup.POST("/core/billing/webhooks/stripe", handlers.StripeWebhookHandler, publicEndpoint.Middleware(), rl.Limit("stripe_webhook", rules.AsaasWebhook))
	// S1c §2: destino do webhook do Stripe por company (mesmo tratamento da rota acima).
	userGroup.POST("/core/billing/webhooks/stripe/:companyRef", handlers.StripeWebhookHandler, publicEndpoint.Middleware(), rl.Limit("stripe_webhook", rules.AsaasWebhook))

	s.logger.Info("Rotas configuradas com sucesso com proteção de Rate Limit",
		zap.String("port", s.config.Server.Port),
	)
}

// HealthHandler verifica o status do serviço
// @Summary Health check
// @Description Verifica se o serviço está funcionando corretamente
// @Tags health
// @Produce json
// @Success 200 {object} map[string]string "Serviço funcionando"
// @Router /health [get]
func (s *serverImpl) HealthHandler(c echo.Context) error {
	return c.JSON(http.StatusOK, map[string]string{
		"status":  "ok",
		"service": "bff-core",
		"version": "1.0.0",
	})
}
