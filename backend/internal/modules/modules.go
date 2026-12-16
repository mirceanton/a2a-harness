// Package modules is the composition root for feature modules.
// Auth is deliberately first so its middleware is outermost and identity is available to later modules.
package modules

import (
	"context"
	"errors"
	"log/slog"

	"github.com/google/uuid"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/access"
	"github.com/mirceanton/a2a-harness/backend/internal/agents"
	"github.com/mirceanton/a2a-harness/backend/internal/agents/catalog"
	"github.com/mirceanton/a2a-harness/backend/internal/agents/icons"
	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/approvals"
	"github.com/mirceanton/a2a-harness/backend/internal/attachments"
	"github.com/mirceanton/a2a-harness/backend/internal/auth"
	"github.com/mirceanton/a2a-harness/backend/internal/automations"
	"github.com/mirceanton/a2a-harness/backend/internal/branding"
	"github.com/mirceanton/a2a-harness/backend/internal/chats"
	"github.com/mirceanton/a2a-harness/backend/internal/chats/generic"
	"github.com/mirceanton/a2a-harness/backend/internal/credentials"
	"github.com/mirceanton/a2a-harness/backend/internal/credentials/inject"
	"github.com/mirceanton/a2a-harness/backend/internal/credentials/preflight"
	"github.com/mirceanton/a2a-harness/backend/internal/mcp"
	"github.com/mirceanton/a2a-harness/backend/internal/notify"
	"github.com/mirceanton/a2a-harness/backend/internal/renders"
	"github.com/mirceanton/a2a-harness/backend/internal/settings"
	"github.com/mirceanton/a2a-harness/backend/internal/shares"
	"github.com/mirceanton/a2a-harness/backend/internal/voice"
	"github.com/mirceanton/a2a-harness/backend/internal/worker/workermodule"
)

// All returns every feature module registered in the application.
// The worker module is last so other modules can register their
// job workers and periodic jobs on Deps.Jobs before the River
// client is built.
func All() []app.Module {
	notifications := notify.NewModule()
	userTokens := auth.NewUserTokenProvider()
	credentialModule := credentials.NewModule(
		credentials.WithIdentity(credentialIdentity),
		credentials.WithHandlerOptions(auth.Interceptor()),
		credentials.WithRequire(auth.Require),
	)
	// The credential hook serves AgentGateway's per-user token lookups (T25) and checks a user's token with the
	// provider when a run reports an upstream 401.
	credentialHook := inject.NewModule(
		inject.WithCredentials(func() inject.Credentials {
			if s := credentialModule.Service(); s != nil {
				return s
			}
			return nil
		}),
		inject.WithModes(access.LazyModes(slog.Default())),
	)
	// The pre-flight check stops a turn whose agent acts through an app the user has not connected (S7). It reads
	// the credential service per call: the store may be off, and then the gateway's FailClosed hook decides.
	connections := preflight.New(func() preflight.Credentials {
		if s := credentialModule.Service(); s != nil {
			return s
		}
		return nil
	}, slog.Default())
	// Approvals watch the tracker for pauses, so they are built first and registered before a2a.
	var a2aModule *a2a.Module
	var catalogModule *catalog.Module
	var genericChat *generic.Generic
	var approvalModule *approvals.Module
	// Automations are built first: the approvals module serves their run RPCs on InboxService and asks them
	// to keep a read-only run's approvals quiet.
	automationModule := automations.NewModule(
		automations.WithIdentity(automationIdentity),
		automations.WithHandlerOptions(auth.Interceptor()),
		automations.WithTracker(func() *a2a.Tracker { return a2aModule.Tracker() }),
		automations.WithAgents(func() automations.Agents {
			if c := catalogModule.Catalog(); c != nil {
				return c
			}
			return nil
		}),
		automations.WithApprovals(func() *approvals.Service { return approvalModule.Service() }),
		automations.WithTokens(userTokens),
		automations.WithNotifier(notifications.Service),
		automations.WithConnections(func() automations.Connections { return connections }),
		automations.WithKeyring(func() (automations.Sealer, error) { return auth.ConfiguredKeyring() }),
		automations.WithTargetCheck(func(namespace, name string) error { return genericChat.CheckAutomationTarget(namespace, name) }),
	)
	approvalModule = approvals.NewModule(
		approvals.WithResponder(func() approvals.Responder {
			if t := a2aModule.Tracker(); t != nil {
				return t
			}
			return nil
		}),
		approvals.WithIdentity(approvalIdentity),
		approvals.WithNotifier(automationModule.ApprovalNotifier(notifications.Service)),
		approvals.WithRuns(automationModule.Runs),
		approvals.WithHandlerOptions(auth.Interceptor()),
	)
	attachmentModule := attachments.NewModule()
	a2aModule = a2a.NewModule(a2a.WithFileWriter(attachmentModule), a2a.WithUserTokens(userTokens), a2a.WithChatErrorHook(credentialHook.OnChatError), a2a.WithObserver(approvalModule), a2a.WithRunFailed(notifications.Service.RunFailed))
	genericChat = generic.New(func() generic.Runner {
		if t := a2aModule.Tracker(); t != nil {
			return t
		}
		return nil
	})
	// The agents module (T28) serves the agent-change RPCs through the catalog's AgentService and follows open PRs.
	agentModule := agents.NewModule(
		agents.WithIdentity(agentIdentity),
		agents.WithCatalog(func() *catalog.Catalog { return catalogModule.Catalog() }),
		agents.WithModes(agents.Modes(access.LazyModes(slog.Default()))),
		agents.WithModels(genericChat.Models),
	)
	catalogModule = catalog.NewModule(
		catalog.WithChanges(func() catalog.Changes { return agentModule.Changes() }),
		catalog.WithPickers(genericChat),
		catalog.WithTokenSource(auth.AccessToken),
		catalog.WithHandlerOptions(auth.Interceptor()),
	)
	voiceModule := &voice.Module{}
	settingsModule := settings.NewModule(
		settings.WithModels(func(ctx context.Context) []*harnessv1.Model { return genericChat.Models(ctx) }),
		settings.WithConnected(notifications.Service.Connected),
		settings.WithVoice(voiceModule.Capabilities),
	)
	// Access (T32) evaluates the AgentGateway policies for the signed-in user's roles; the profile handler
	// delegates ListAccess to it.
	accessService := access.NewLazy(slog.Default(), accessIdentity, accessClientRoles, func() access.AgentLister {
		if c := catalogModule.Catalog(); c != nil {
			return catalogAgents{c}
		}
		return nil
	})
	// The MCP endpoint serves platform management (introspection, agent changes, automations) on its own
	// listener for AgentGateway's mcp listener, in caller-token passthrough mode: it verifies the caller's
	// Keycloak token itself and wraps the same services, as the same user.
	mcpModule := mcp.NewModule(
		mcp.WithAgents(func() *agents.Service { return agentModule.Service() }),
		mcp.WithAutomations(func() *automations.Service { return automationModule.Service() }),
		mcp.WithCatalog(func() *catalog.Catalog { return catalogModule.Catalog() }),
		mcp.WithPickers(genericChat),
		mcp.WithAccess(func() *access.Service { return accessService.Service() }),
	)
	return []app.Module{
		auth.NewModuleWithNotifications(userTokens, notifications.Service,
			auth.WithSettings(func() auth.SettingsService {
				if s := settingsModule.Service(); s != nil {
					return s
				}
				return nil
			}),
			auth.WithAccess(func() auth.AccessService {
				if s := accessService.Service(); s != nil {
					return s
				}
				return nil
			}),
		),
		branding.Module{},
		notifications,
		voiceModule,
		settingsModule,
		approvalModule,
		attachmentModule,
		a2aModule,
		catalogModule,
		agentModule,
		genericChat,
		automationModule,
		chats.NewModule(a2aModule, catalogModule, append(chatAuth(), chats.WithAttachmentResolver(attachmentModule), chats.WithModelChatSender(genericChat), chats.WithConnections(func() chats.Connections { return connections }))...),
		shares.Module{Attachments: attachmentModule},
		&renders.Module{Attachments: attachmentModule},
		icons.NewModule(icons.WithTokenSource(auth.AccessToken), icons.WithMiddleware(auth.Require)),
		credentialModule,
		credentialHook,
		mcpModule,
		workermodule.Module{},
	}
}

// chatAuth connects chats to the session: the identity comes from the authenticated user and the
// token is fetched lazily (and fresh) for the request that needs it; anonymous calls stop at the interceptor.
func chatAuth() []chats.Option {
	return []chats.Option{
		chats.WithIdentity(chatIdentity),
		chats.WithHandlerOptions(auth.Interceptor()),
	}
}

func chatIdentity(ctx context.Context) (chats.Identity, error) {
	user, ok := auth.FromContext(ctx)
	if !ok {
		return chats.Identity{}, errors.New("no authenticated user")
	}
	id, err := uuid.Parse(user.ID)
	if err != nil {
		return chats.Identity{}, err
	}
	return chats.Identity{UserID: id, IsAdmin: user.IsAdmin, Token: func() (string, error) { return auth.AccessToken(ctx) }}, nil
}

func approvalIdentity(ctx context.Context) (approvals.Identity, error) {
	user, ok := auth.FromContext(ctx)
	if !ok {
		return approvals.Identity{}, errors.New("no authenticated user")
	}
	id, err := uuid.Parse(user.ID)
	if err != nil {
		return approvals.Identity{}, err
	}
	return approvals.Identity{UserID: id, IsAdmin: user.IsAdmin, Token: func() (string, error) { return auth.AccessToken(ctx) }}, nil
}

func automationIdentity(ctx context.Context) (automations.Identity, error) {
	user, ok := auth.FromContext(ctx)
	if !ok {
		return automations.Identity{}, errors.New("no authenticated user")
	}
	id, err := uuid.Parse(user.ID)
	if err != nil {
		return automations.Identity{}, err
	}
	return automations.Identity{UserID: id, IsAdmin: user.IsAdmin, Token: func() (string, error) { return auth.AccessToken(ctx) }}, nil
}

func agentIdentity(ctx context.Context) (agents.Identity, error) {
	user, ok := auth.FromContext(ctx)
	if !ok {
		return agents.Identity{}, errors.New("no authenticated user")
	}
	id, err := uuid.Parse(user.ID)
	if err != nil {
		return agents.Identity{}, err
	}
	name := user.Username
	if name == "" {
		name = user.Name
	}
	if name == "" {
		name = user.Email
	}
	return agents.Identity{UserID: id, Username: name, IsAdmin: user.IsAdmin}, nil
}

func credentialIdentity(ctx context.Context) (uuid.UUID, error) {
	user, ok := auth.FromContext(ctx)
	if !ok {
		return uuid.Nil, errors.New("no authenticated user")
	}
	return uuid.Parse(user.ID)
}

// accessIdentity gives the Access service the signed-in user's roles.
func accessIdentity(ctx context.Context) ([]string, bool) {
	user, ok := auth.FromContext(ctx)
	if !ok {
		return nil, false
	}
	return user.Roles, true
}

// catalogAgents adapts the agent catalog to the Access service's AgentLister.
type catalogAgents struct{ catalog *catalog.Catalog }

func (c catalogAgents) ListAgents(ctx context.Context) ([]access.CatalogAgent, error) {
	entries, err := c.catalog.List(ctx, nil) // no card fetches: Access only needs names and kinds
	if err != nil {
		return nil, err
	}
	out := make([]access.CatalogAgent, 0, len(entries))
	for _, e := range entries {
		out = append(out, access.CatalogAgent{Namespace: e.Ref.Namespace, Name: e.Name, Info: e.Proto()})
	}
	return out, nil
}

// accessClientRoles gives the Access service the signed-in user's client roles (the gateway client's roles in
// the token's resource_access), so model policies on jwt.resource_access["agentgateway"].roles evaluate as at the gateway.
func accessClientRoles(ctx context.Context) map[string][]string {
	user, _ := auth.FromContext(ctx)
	return user.ClientRoles
}
