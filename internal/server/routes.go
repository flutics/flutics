package server

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/approute"
	"github.com/flutics/flutics/internal/auth"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/manifest"
	"github.com/flutics/flutics/internal/rbac"
)

const ws = "/api/v1/workspaces/{ws}"
const wsW = "/api/v1/w/{ws}"
const appW = "/api/v1/w/{ws}/apps"
const pubAppW = "/api/v1/public/w/{ws}/apps"

func (s *Server) buildRoutes() []Route {
	return []Route{
		// auth
		{"POST", "/api/v1/auth/login", Public, "", s.login},
		{"POST", "/api/v1/auth/discover", Public, "", s.authDiscover},
		{"POST", "/api/v1/auth/accept-invite", Public, "", s.acceptInvite},
		{"POST", "/api/v1/auth/password-reset/request", Public, "", s.requestPasswordReset},
		{"POST", "/api/v1/auth/password-reset/verify", Public, "", s.verifyPasswordReset},
		{"POST", "/api/v1/auth/password-reset", Public, "", s.resetPassword},
		{"POST", "/api/v1/auth/logout", Session, "", s.logout},
		{"POST", "/api/v1/auth/cli", Public, "", s.cliLogin},
		{"POST", "/api/v1/auth/cli/exchange", Public, "", s.cliExchange},
		{"GET", "/cli/authorize", Public, "", s.cliAuthorizePage},
		{"POST", "/cli/authorize", Public, "", s.cliAuthorizeApprove},
		{"GET", "/api/v1/auth/providers", Public, "", s.providers},
		{"GET", "/api/v1/manifest/schema", Public, "", s.manifestSchema},
		{"GET", "/api/v1/public/shell-config", Public, "", s.publicShellConfig},
		{"GET", "/api/v1/public/workspaces/{slug}/branding", Public, "", s.publicWorkspaceBranding},
		{"GET", "/api/v1/public/workspaces/{slug}/branding/{kind}", Public, "", s.publicBrandingAsset},
		// --- Sprint 3 / Track A: instance branding ---
		{"GET", "/api/v1/public/branding", Public, "", s.publicInstanceBranding},
		{"GET", "/api/v1/public/branding/{kind}", Public, "", s.publicInstanceBrandingAsset},
		{"GET", "/api/v1/permissions", User, "", s.permissionCatalog},

		// current user
		{"GET", "/api/v1/me", User, "", s.me},
		{"PATCH", "/api/v1/me", Session, "", s.updateMe},
		{"POST", "/api/v1/me/password", Session, "", s.changePassword},
		{"PUT", "/api/v1/me/prefs", User, "", s.putPrefs},
		{"PUT", "/api/v1/me/notify-prefs", User, "", s.putNotifyPrefs},
		{"GET", "/api/v1/me/tokens", User, "", s.listTokens},
		{"POST", "/api/v1/me/tokens", Session, "", s.createToken},
		{"DELETE", "/api/v1/me/tokens/current", User, "", s.revokeCurrentToken},
		{"DELETE", "/api/v1/me/tokens/{id}", Session, "", s.revokeToken},
		{"GET", "/api/v1/me/oauth/grants", User, "", s.listOAuthGrants},
		{"DELETE", "/api/v1/me/oauth/grants/{id}", Session, "", s.revokeOAuthGrant},
		{"GET", "/api/v1/me/shared", User, "", s.meShared},
		{"GET", "/api/v1/me/notifications", User, "", s.listNotifications},
		{"POST", "/api/v1/me/notifications/read", Session, "", s.markNotificationsRead},
		{"GET", "/api/v1/me/pins", User, "", s.listPins},
		{"POST", "/api/v1/me/pins", User, "", s.setPin},
		{"DELETE", "/api/v1/me/pins/{app}", User, "", s.clearPin},
		{"GET", "/api/v1/oauth/consent-info", Session, "", s.oauthConsentInfo},
		{"POST", "/api/v1/oauth/consent", Session, "", s.oauthConsent},

		// workspaces
		{"GET", "/api/v1/workspaces", User, "", s.listWorkspaces},
		{"POST", "/api/v1/workspaces", Session, "", s.createWorkspace},
		{"GET", ws, User, rbac.WorkspacesRead, s.getWorkspace},
		{"PATCH", ws, Session, rbac.WorkspacesUpdate, s.renameWorkspace},
		{"DELETE", ws, Session, rbac.WorkspacesDelete, s.deleteWorkspace},
		{"GET", ws + "/branding", User, rbac.WorkspacesRead, s.getWorkspaceBranding},
		{"PUT", ws + "/branding", Session, rbac.WorkspacesUpdate, s.putWorkspaceBranding},
		{"POST", ws + "/branding/{kind}", Session, rbac.WorkspacesUpdate, s.uploadBrandingAsset},
		{"GET", ws + "/layout", User, rbac.WorkspacesRead, s.getLayout},
		{"PUT", ws + "/layout", User, rbac.WorkspacesRead, s.putLayout},
		{"GET", ws + "/audit", User, rbac.WorkspacesUpdate, s.audit},
		{"GET", ws + "/audit/{id}", User, rbac.WorkspacesUpdate, s.auditByID},
		{"GET", ws + "/audit/meta", User, rbac.WorkspacesUpdate, s.auditMeta},
		{"GET", ws + "/audit/export", User, rbac.WorkspacesUpdate, s.auditExport},
		{"GET", ws + "/query-limits", User, rbac.WorkspacesUpdate, s.getWorkspaceQueryLimits},
		{"PUT", ws + "/query-limits", Session, rbac.WorkspacesUpdate, s.putWorkspaceQueryLimits},
		{"GET", ws + "/quotas", User, rbac.WorkspacesUpdate, s.listWorkspaceQuotas},
		{"PUT", ws + "/quotas", Session, rbac.WorkspacesUpdate, s.putWorkspaceQuota},
		// app events: overview, pause, dead letters, retry, replay
		{"GET", ws + "/app-events", User, rbac.WorkspacesUpdate, s.appEvents},
		{"GET", ws + "/app-events/deliveries", User, rbac.WorkspacesUpdate, s.appEventDeliveries},
		{"PATCH", ws + "/app-events/subscriptions/{id}", User, rbac.WorkspacesUpdate, s.setEventSubscription},
		{"POST", ws + "/app-events/deliveries/{id}/retry", User, rbac.WorkspacesUpdate, s.retryEventDelivery},
		{"POST", ws + "/app-events/events/{id}/replay", User, rbac.WorkspacesUpdate, s.replayEvent},
		{"GET", ws + "/allowlists", User, rbac.WorkspacesUpdate, s.getAllowlists},
		{"PUT", ws + "/allowlists/{kind}", Session, rbac.WorkspacesUpdate, s.putWorkspaceAllowlist},

		// apps + datasets (scoped /api/v1/w/{ws}/apps/…)
		{"GET", appW, User, rbac.AppsRead, s.listApps},
		{"GET", wsW + "/links", AppOrUser, rbac.AppsRead, s.workspaceLinks},
		{"POST", wsW + "/search", AppOrUser, rbac.AppsRead, s.workspaceSearch},
		{"POST", appW + "/validate", User, rbac.AppsRead, s.validate},
		{"POST", appW + "/publish", User, rbac.AppsCreate + "|" + rbac.AppsUpdate, s.publish},
		{"POST", ws + "/apps/publish", User, rbac.AppsCreate + "|" + rbac.AppsUpdate, s.publish},
		{"POST", ws + "/datasets", User, rbac.WorkspacesUpdate, s.publishDataset},
		{"GET", appW + "/{slug}", User, rbac.AppsRead, s.getApp},
		{"GET", appW + "/{slug}/auto-update", User, rbac.AppsRead, s.getAppMarketplaceAutoUpdate},
		{"PUT", appW + "/{slug}/auto-update", Session, rbac.AppsUpdate, s.putAppMarketplaceAutoUpdate},
		{"DELETE", appW + "/{slug}", User, rbac.AppsDelete, s.deleteApp},
		{"POST", appW + "/{slug}/token", Session, rbac.AppsRead + "|" + externalPerm, s.appToken},
		{"POST", appW + "/{slug}/queries/{id}", AppOrUser, rbac.AppsRead + "|" + externalPerm, s.appQuery},
		{"POST", appW + "/{slug}/actions/{id}", AppOrUser, rbac.AppsExecute + "|" + externalPerm, s.appAction},
		{"POST", appW + "/{slug}/integrations/meta/messages", AppRT, rbac.AppsExecute, s.metaSend},
		{"POST", appW + "/{slug}/integrations/meta/connect", AppRT, rbac.AppsExecute, s.metaConnect},
		{"POST", appW + "/{slug}/integrations/meta/connections", AppRT, rbac.AppsExecute, s.metaConnections},
		{"POST", appW + "/{slug}/integrations/meta/disconnect", AppRT, rbac.AppsExecute, s.metaDisconnect},
		{"GET", appW + "/{slug}/schedules", User, rbac.AppsRead, s.listAppSchedules},
		{"PATCH", appW + "/{slug}/schedules/{name}", User, rbac.AppsUpdate, s.setAppSchedule},
		{"POST", appW + "/{slug}/schedules/{name}/run", User, rbac.AppsUpdate, s.runAppSchedule},
		{"GET", appW + "/{slug}/documents", User, rbac.AppsRead, s.listDocuments},
		{"PUT", appW + "/{slug}/documents/{id}", User, rbac.AppsUpdate, s.setDocument},
		{"POST", appW + "/{slug}/documents/{id}/render", AppOrUser, rbac.AppsRead + "|" + externalPerm, s.renderDocument},
		{"GET", appW + "/{slug}/tables/{table}/export.csv", AppOrUser, rbac.AppsRead, s.exportCSV},
		{"POST", appW + "/{slug}/tables/{table}/import", AppOrUser, rbac.AppsExecute, s.importCSV},
		{"POST", appW + "/{slug}/cache/{namespace}/get", AppRT, rbac.AppsRead, s.cacheGet},
		{"GET", appW + "/{slug}/app-events", AppRT, rbac.AppsRead, s.appEventState},
		{"GET", appW + "/{slug}/app-events/own", AppRT, rbac.AppsRead, s.appEventOwn},
		{"GET", appW + "/{slug}/app-events/own/deliveries", AppRT, rbac.AppsRead, s.appEventOwnDeliveries},
		{"POST", appW + "/{slug}/queue/{action}", AppRT, rbac.AppsExecute, s.queueSend},
		{"GET", appW + "/{slug}/records/{table}/{id}/comments", AppRT, rbac.AppsRead, s.listComments},
		{"POST", appW + "/{slug}/records/{table}/{id}/comments", AppRT, rbac.AppsExecute, s.addComment},
		{"PATCH", appW + "/{slug}/records/{table}/{id}/comments/{cid}", AppRT, rbac.AppsExecute, s.editComment},
		{"DELETE", appW + "/{slug}/records/{table}/{id}/comments/{cid}", AppRT, rbac.AppsExecute, s.deleteComment},
		{"POST", appW + "/{slug}/realtime", AppRT, rbac.AppsRead, s.realtimeStream},
		{"POST", appW + "/{slug}/uploads", AppOrUser, rbac.AppsExecute + "|" + externalPerm, s.rtUpload},
		{"DELETE", appW + "/{slug}/uploads/{id}", AppOrUser, rbac.AppsExecute + "|" + externalPerm, s.rtDeleteUpload},
		{"POST", appW + "/{slug}/files/{id}/url", AppOrUser, rbac.AppsRead + "|" + externalPerm, s.rtFileURL},
		{"POST", appW + "/{slug}/deliveries", AppOrUser, rbac.AppsExecute + "|" + externalPerm, s.rtCreateDelivery},
		// agent access (per-app tools, calls and admin switches)
		{"GET", ws + "/agent/tools", User, rbac.AppsRead, s.agentTools},
		{"POST", ws + "/agent/call", User, rbac.AppsRead + "|" + rbac.AppsExecute, s.agentCall},
		{"POST", ws + "/agent/upload", User, rbac.AppsExecute, s.agentUpload},
		{"GET", ws + "/agent/settings", User, rbac.WorkspacesUpdate, s.agentSettingsGet},
		{"PUT", ws + "/agent/settings", Session, rbac.WorkspacesUpdate, s.agentSettingsPut},
		{"POST", ws + "/config/apply", User, rbac.WorkspacesUpdate, s.applyWorkspaceConfig},
		{"GET", ws + "/config/export", User, rbac.WorkspacesRead, s.exportWorkspaceConfig},
		{"POST", ws + "/export", Session, rbac.WorkspacesUpdate, s.exportWorkspaceData},

		{"GET", appW + "/{slug}/audience", User, rbac.AppsRead, s.getAppAudience},
		{"PUT", appW + "/{slug}/audience", User, rbac.AppsUpdate, s.putAppAudience},

		// folders + cross-workspace shares (no folders:* permission by design; spec §5)
		{"GET", ws + "/folders", User, rbac.AppsRead, s.listFolders},
		{"POST", ws + "/folders", User, rbac.AppsCreate, s.createFolder},
		{"PATCH", ws + "/folders/{id}", User, rbac.AppsUpdate, s.patchFolder},
		{"DELETE", ws + "/folders/{id}", User, rbac.AppsUpdate, s.deleteFolder},
		{"PUT", appW + "/{slug}/folder", User, rbac.AppsUpdate, s.setAppFolder},
		{"GET", ws + "/folders/{id}/shares", User, rbac.AppsRead, s.listFolderShares},
		{"POST", ws + "/folders/{id}/shares", User, rbac.AppsUpdate, s.createFolderShare},
		{"DELETE", ws + "/folders/{id}/shares/{sid}", User, rbac.AppsUpdate, s.revokeFolderShare},
		{"GET", appW + "/{slug}/shares", User, rbac.AppsRead, s.listAppShares},
		{"POST", appW + "/{slug}/shares", User, rbac.AppsUpdate, s.createAppShare},
		{"DELETE", appW + "/{slug}/shares/{sid}", User, rbac.AppsUpdate, s.revokeAppShare},
		{"GET", ws + "/sharing-settings", User, rbac.WorkspacesUpdate, s.getSharingSettings},
		{"PUT", ws + "/sharing-settings", Session, rbac.WorkspacesUpdate, s.putSharingSettings},
		{"GET", ws + "/marketplace/auto-update", User, rbac.WorkspacesRead, s.getWorkspaceMarketplaceAutoUpdate},
		{"PUT", ws + "/marketplace/auto-update", Session, rbac.WorkspacesUpdate, s.putWorkspaceMarketplaceAutoUpdate},
		{"GET", ws + "/external/apps", User, externalPerm, s.listExternalApps},
		{"GET", ws + "/external-users", User, rbac.UsersRead, s.listExternalUsers},
		{"POST", ws + "/external-users", User, rbac.UsersCreate, s.inviteExternalUser},
		{"GET", ws + "/external-invites", User, rbac.UsersRead, s.listExternalInvites},
		{"DELETE", ws + "/external-invites/{id}", User, rbac.UsersDelete, s.revokeExternalInvite},

		{"POST", pubAppW + "/{slug}/token", Public, "", s.publicAppToken},
		{"POST", pubAppW + "/{slug}/queries/{id}", Public, "", s.publicQuery},
		{"POST", pubAppW + "/{slug}/actions/{id}", Public, "", s.publicAction},
		{"POST", pubAppW + "/{slug}/hooks/{id}", Public, "", s.hookAction},

		// data sharing
		{"GET", ws + "/grants", User, rbac.AppsRead, s.listGrants},
		{"POST", ws + "/grants/{id}", User, rbac.AppsRead, s.decideGrant},
		{"POST", ws + "/grants", User, rbac.AppsRead, s.shareExport},

		{"GET", "/api/v1/rt/files/{id}", Public, "", s.rtFileGet},
		{"GET", "/api/v1/rt/deliveries/{id}", Public, "", s.rtDeliveryGet},

		// directory
		{"GET", ws + "/users", User, rbac.UsersRead, s.listUsers},
		{"POST", ws + "/users", User, rbac.UsersCreate, s.addUser},
		{"PATCH", ws + "/users/{id}", User, rbac.UsersUpdate, s.updateUser},
		{"PUT", ws + "/users/{id}/roles", User, rbac.UsersUpdate, s.setUserRoles},
		{"DELETE", ws + "/users/{id}", User, rbac.UsersDelete, s.removeUser},
		{"GET", ws + "/groups", User, rbac.GroupsRead, s.listGroups},
		{"POST", ws + "/groups", User, rbac.GroupsCreate, s.createGroup},
		{"PATCH", ws + "/groups/{id}", User, rbac.GroupsUpdate, s.updateGroup},
		{"PUT", ws + "/groups/{id}/members", User, rbac.GroupsUpdate, s.setGroupMembers},
		{"PUT", ws + "/groups/{id}/roles", User, rbac.GroupsUpdate, s.setGroupRoles},
		{"DELETE", ws + "/groups/{id}", User, rbac.GroupsDelete, s.deleteGroup},

		// org directory groups (RBAC subjects for grants)
		{"GET", "/api/v1/org/groups", User, rbac.GroupsRead, s.listOrgGroups},
		{"POST", "/api/v1/org/groups", Session, rbac.GroupsCreate, s.createOrgGroup},
		{"PATCH", "/api/v1/org/groups/{id}", Session, rbac.GroupsUpdate, s.updateOrgGroup},
		{"PUT", "/api/v1/org/groups/{id}/members", Session, rbac.GroupsUpdate, s.setOrgGroupMembers},
		{"DELETE", "/api/v1/org/groups/{id}", Session, rbac.GroupsDelete, s.deleteOrgGroup},

		{"GET", "/api/v1/org/roles", User, rbac.UsersRead, s.listOrgRoles},
		{"POST", "/api/v1/org/roles", Session, rbac.UsersUpdate, s.createOrgRole},
		{"PATCH", "/api/v1/org/roles/{id}", Session, rbac.UsersUpdate, s.updateOrgRole},
		{"DELETE", "/api/v1/org/roles/{id}", Session, rbac.UsersUpdate, s.deleteOrgRole},

		{"GET", "/api/v1/org/grants", User, rbac.UsersRead, s.listOrgGrants},
		{"PUT", "/api/v1/org/grants", Session, rbac.UsersUpdate, s.putOrgGrants},
		// GitHub App: connected accounts (organization administrators) and repository links
		{"GET", "/api/v1/org/github", Session, "", s.listGitHubAccounts},
		{"POST", "/api/v1/org/github/connect", Session, "", s.connectGitHub},
		{"POST", "/api/v1/org/github/disconnect", Session, "", s.disconnectGitHub},
		{"GET", ws + "/repo-links", Session, rbac.WorkspacesUpdate, s.listRepoLinks},
		{"POST", ws + "/repo-links", Session, rbac.WorkspacesUpdate, s.createRepoLink},
		{"DELETE", ws + "/repo-links/{id}", Session, rbac.WorkspacesUpdate, s.deleteRepoLink},
		{"GET", "/api/v1/org/billing", User, rbac.BillingView, s.getOrgBilling},
		{"PATCH", "/api/v1/org/billing", Session, rbac.BillingManage, s.patchOrgBilling},
		{"GET", "/api/v1/org/marketplace/listings", User, rbac.WorkspacesUpdate, s.marketplaceListings},
		{"GET", "/api/v1/org/marketplace/listings/{publisher}/{slug}", User, rbac.WorkspacesUpdate, s.marketplaceListingDetail},
		{"GET", "/api/v1/org/marketplace/listings/{publisher}/{slug}/groups", User, rbac.WorkspacesUpdate, s.marketplaceListingGroups},
		{"POST", "/api/v1/org/marketplace/install", Session, rbac.WorkspacesUpdate, s.marketplaceInstall},
		{"GET", "/api/v1/admin/marketplace/auto-update", Session, InstanceAdmin, s.getAdminMarketplaceAutoUpdate},
		{"PUT", "/api/v1/admin/marketplace/auto-update", Session, InstanceAdmin, s.putAdminMarketplaceAutoUpdate},

		{"GET", ws + "/roles", User, rbac.WorkspacesRead, s.listRoles},
		{"POST", ws + "/roles", User, rbac.WorkspacesUpdate, s.createRole},
		{"PATCH", ws + "/roles/{id}", User, rbac.WorkspacesUpdate, s.updateRole},
		{"DELETE", ws + "/roles/{id}", User, rbac.WorkspacesUpdate, s.deleteRole},

		// identity provider + provisioning
		{"GET", ws + "/sso", Session, rbac.WorkspacesUpdate, s.getSSO},
		{"PUT", ws + "/sso", Session, rbac.WorkspacesUpdate, s.putSSO},
		{"GET", ws + "/directory-sync", Session, rbac.WorkspacesUpdate, s.getDirectorySync},
		{"PUT", ws + "/directory-sync", Session, rbac.WorkspacesUpdate, s.putDirectorySync},
		{"POST", ws + "/directory-sync/run", Session, rbac.WorkspacesUpdate, s.runDirectorySync},
		{"GET", ws + "/scim-tokens", Session, rbac.WorkspacesUpdate, s.listSCIMTokens},
		{"POST", ws + "/scim-tokens", Session, rbac.WorkspacesUpdate, s.createSCIMToken},
		{"DELETE", ws + "/scim-tokens/{id}", Session, rbac.WorkspacesUpdate, s.revokeSCIMToken},
		{"GET", ws + "/service-tokens", Session, rbac.WorkspacesUpdate, s.listServiceTokens},
		{"POST", ws + "/service-tokens", Session, rbac.WorkspacesUpdate, s.createServiceToken},
		{"DELETE", ws + "/service-tokens/{id}", Session, rbac.WorkspacesUpdate, s.revokeServiceToken},

		// instance service tokens: not bound to one workspace, so one CI token
		// can plan and apply infra for every environment
		{"GET", "/api/v1/admin/service-tokens", Session, InstanceAdmin, s.listInstanceServiceTokens},
		{"POST", "/api/v1/admin/service-tokens", Session, InstanceAdmin, s.createInstanceServiceToken},
		{"DELETE", "/api/v1/admin/service-tokens/{id}", Session, InstanceAdmin, s.revokeInstanceServiceToken},

		{"GET", "/api/v1/admin/connections", Session, InstanceAdmin, s.listAdminConnections},
		{"POST", "/api/v1/admin/connections", Session, InstanceAdmin, s.createAdminConnection},
		{"PUT", "/api/v1/admin/connections/{id}", Session, InstanceAdmin, s.updateAdminConnection},
		{"DELETE", "/api/v1/admin/connections/{id}", Session, InstanceAdmin, s.deleteAdminConnection},
		{"PUT", "/api/v1/admin/connections/{id}/availability", Session, InstanceAdmin, s.putAdminConnectionAvailability},
		{"POST", "/api/v1/admin/connections/{id}/test", Session, InstanceAdmin, s.testAdminConnection},
		{"GET", "/api/v1/admin/connections/{id}/oauth/start", Session, InstanceAdmin, s.adminSnowflakeOAuthStart},
		{"GET", "/api/v1/admin/connections/{id}/warehouses", Session, InstanceAdmin, s.listAdminConnectionWarehouses},
		{"GET", ws + "/connections/available", Session, rbac.WorkspacesUpdate, s.listAvailableConnections},
		{"POST", ws + "/connections/enable", Session, rbac.WorkspacesUpdate, s.enableWorkspaceConnection},
		{"GET", "/api/v1/me/snowflake/connections", Session, "", s.snowflakeOAuthStatus},
		{"GET", "/api/v1/me/snowflake/connections/{id}/oauth/start", Session, "", s.snowflakeOAuthStart},
		{"DELETE", "/api/v1/me/snowflake/connections/{id}", Session, "", s.snowflakeOAuthDisconnect},
		{"GET", "/api/v1/auth/snowflake/callback", Session, "", s.snowflakeOAuthCallback},
		{"GET", ws + "/connections", User, rbac.WorkspacesRead, s.listConnections},
		{"DELETE", ws + "/connections/{id}", Session, rbac.WorkspacesUpdate, s.disableWorkspaceConnection},
		{"POST", ws + "/connections/{id}/test", Session, rbac.WorkspacesUpdate, s.testWorkspaceConnection},

		{"GET", ws + "/secrets", Session, rbac.WorkspacesUpdate + "|" + rbac.AppsCreate, s.listWorkspaceSecrets},
		{"PUT", ws + "/secrets/{name}", Session, rbac.WorkspacesUpdate, s.putWorkspaceSecret},
		{"PATCH", ws + "/secrets/{name}", Session, rbac.WorkspacesUpdate, s.patchWorkspaceSecret},
		{"DELETE", ws + "/secrets/{name}", Session, rbac.WorkspacesUpdate, s.deleteWorkspaceSecret},

		{"GET", ws + "/email", Session, rbac.WorkspacesUpdate, s.getWorkspaceEmail},
		{"PUT", ws + "/email", Session, rbac.WorkspacesUpdate, s.putWorkspaceEmail},
		{"GET", ws + "/email/outbox", Session, rbac.WorkspacesUpdate, s.listEmailOutbox},
		{"POST", ws + "/email/outbox/{id}/retry", Session, rbac.WorkspacesUpdate, s.retryEmailOutbox},
		{"POST", ws + "/email/outbox/{id}/cancel", Session, rbac.WorkspacesUpdate, s.cancelEmailOutbox},
		{"POST", ws + "/email/test", Session, rbac.WorkspacesUpdate, s.testWorkspaceEmail},

		// event log
		{"GET", ws + "/events", User, rbac.WorkspacesUpdate, s.listEvents},
		{"GET", ws + "/events/meta", User, rbac.WorkspacesUpdate, s.eventMeta},
		{"GET", ws + "/events/{id}", User, rbac.WorkspacesUpdate, s.getEvent},
		{"POST", ws + "/events/outbox/{seq}/retry", User, rbac.WorkspacesUpdate, s.redriveOutbox},

		// instance settings (storage): instance admins only
		{"GET", "/api/v1/admin/settings/{key}", Session, InstanceAdmin, s.getSetting},
		{"PUT", "/api/v1/admin/settings/{key}", Session, InstanceAdmin, s.putSetting},
		{"DELETE", "/api/v1/admin/settings/{key}", Session, InstanceAdmin, s.resetSetting},
		{"POST", "/api/v1/admin/settings/{key}/test", Session, InstanceAdmin, s.testSetting},
		{"GET", "/api/v1/admin/telemetry", Session, InstanceAdmin, s.getTelemetry},
		{"PUT", "/api/v1/admin/telemetry", Session, InstanceAdmin, s.putTelemetry},
		{"GET", "/api/v1/admin/update", Session, InstanceAdmin, s.getUpdate},
		{"POST", "/api/v1/admin/update/check", Session, InstanceAdmin, s.postUpdateCheck},
		{"POST", "/api/v1/admin/update/apply", Session, InstanceAdmin, s.postUpdateApply},
		{"GET", "/api/v1/admin/cluster", Session, InstanceAdmin, s.getCluster},
		{"GET", "/api/v1/admin/uploads/usage", Session, InstanceAdmin, s.getUploadUsage},
		{"GET", "/api/v1/admin/audit", Session, InstanceAdmin, s.adminAudit},
		{"GET", "/api/v1/admin/audit/{id}", Session, InstanceAdmin, s.adminAuditByID},
		{"GET", "/api/v1/admin/usage", Session, InstanceAdmin, s.getAdminUsage},
		{"GET", "/api/v1/admin/quotas", Session, InstanceAdmin, s.listAdminQuotas},
		{"PUT", "/api/v1/admin/quotas", Session, InstanceAdmin, s.putAdminQuota},
		{"GET", "/api/v1/admin/oauth/clients", Session, InstanceAdmin, s.listAdminOAuthClients},
		{"POST", "/api/v1/admin/oauth/clients", Session, InstanceAdmin, s.createAdminOAuthClient},
		{"PATCH", "/api/v1/admin/oauth/clients/{id}", Session, InstanceAdmin, s.patchAdminOAuthClient},
		{"DELETE", "/api/v1/admin/oauth/clients/{id}", Session, InstanceAdmin, s.deleteAdminOAuthClient},
		{"PUT", "/api/v1/admin/oauth/settings", Session, InstanceAdmin, s.putAdminOAuthSettings},
		{"PUT", "/api/v1/admin/allowlists/{kind}", Session, InstanceAdmin, s.putAdminAllowlist},
		{"GET", "/api/v1/admin/secrets", Session, InstanceAdmin, s.listInstanceSecrets},
		{"PUT", "/api/v1/admin/secrets/{name}", Session, InstanceAdmin, s.putInstanceSecret},
		{"PATCH", "/api/v1/admin/secrets/{name}", Session, InstanceAdmin, s.patchInstanceSecret},
		{"DELETE", "/api/v1/admin/secrets/{name}", Session, InstanceAdmin, s.deleteInstanceSecret},
		// --- Sprint 3 / Track A: branding admin, workspace secrets for instance admins ---
		{"POST", "/api/v1/admin/config/apply", User, InstanceAdmin, s.applyInstanceConfig},
		{"GET", "/api/v1/admin/config/export", User, InstanceAdmin, s.exportInstanceConfig},
		{"GET", "/api/v1/admin/branding", Session, InstanceAdmin, s.getInstanceBranding},
		{"PUT", "/api/v1/admin/branding", Session, InstanceAdmin, s.putInstanceBranding},
		{"POST", "/api/v1/admin/branding/{kind}", Session, InstanceAdmin, s.uploadInstanceBrandingAsset},
		{"GET", "/api/v1/admin/workspaces", Session, InstanceAdmin, s.listAdminWorkspaces},
		{"GET", "/api/v1/admin/workspaces/{ws_id}/secrets", Session, InstanceAdmin, s.listAdminWorkspaceSecrets},
		{"PUT", "/api/v1/admin/workspaces/{ws_id}/secrets/{name}", Session, InstanceAdmin, s.putAdminWorkspaceSecret},
		{"PATCH", "/api/v1/admin/workspaces/{ws_id}/secrets/{name}", Session, InstanceAdmin, s.patchAdminWorkspaceSecret},
		{"DELETE", "/api/v1/admin/workspaces/{ws_id}/secrets/{name}", Session, InstanceAdmin, s.deleteAdminWorkspaceSecret},
		{"GET", "/api/v1/admin/instance-admins", Session, InstanceAdmin, s.listInstanceAdmins},
		{"POST", "/api/v1/admin/instance-admins", Session, InstanceAdmin, s.grantInstanceAdmin},
		{"DELETE", "/api/v1/admin/instance-admins/{user_id}", Session, InstanceAdmin, s.revokeInstanceAdmin},
		// Instance identity: one OIDC provider, SCIM endpoint and IdP→role rules
		// serve every workspace (MDW-106).
		{"GET", "/api/v1/admin/identity", Session, InstanceAdmin, s.getInstanceIdentity},
		{"PUT", "/api/v1/admin/identity", Session, InstanceAdmin, s.putInstanceIdentity},
		{"POST", "/api/v1/admin/identity/reconcile", Session, InstanceAdmin, s.reconcileInstanceIdentity},
		{"GET", "/api/v1/admin/identity/scim-tokens", Session, InstanceAdmin, s.listInstanceSCIMTokens},
		{"POST", "/api/v1/admin/identity/scim-tokens", Session, InstanceAdmin, s.createInstanceSCIMToken},
		{"DELETE", "/api/v1/admin/identity/scim-tokens/{id}", Session, InstanceAdmin, s.revokeInstanceSCIMToken},
		// A password and the login identity it unlocks are instance-wide, so
		// only instance administrators may issue a reset for any local user.
		{"POST", "/api/v1/admin/users/{id}/password-reset", Session, InstanceAdmin, s.adminCreatePasswordReset},
		{"GET", "/api/v1/admin/users/{id}/export", Session, InstanceAdmin, s.adminExportUserData},
		{"POST", "/api/v1/admin/users/{id}/anonymize", Session, InstanceAdmin, s.adminAnonymizeUser},
	}
}

// ---- auth ----

func (s *Server) authDiscover(c *Ctx) error {
	var in struct {
		Email string `json:"email"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	domain := ""
	if at := strings.LastIndex(strings.TrimSpace(in.Email), "@"); at >= 0 && at < len(in.Email)-1 {
		domain = strings.ToLower(strings.TrimSpace(in.Email[at+1:]))
	}
	slug, passwordOK, found, err := s.Svc.DiscoverSSOByDomain(c.R.Context(), domain)
	if err != nil {
		return err
	}
	if !found {
		return c.OK(map[string]any{"method": "password"})
	}
	return c.OK(map[string]any{
		"method":           "sso",
		"redirect":         "/sso/" + slug + "/login",
		"require_password": passwordOK,
	})
}

func (s *Server) login(c *Ctx) error {
	var in struct{ Email, Password string }
	if err := c.Bind(&in); err != nil {
		return err
	}
	ctx := c.R.Context()
	email := strings.TrimSpace(in.Email)
	u, err := s.Svc.Login(ctx, email, in.Password)
	if err != nil {
		s.Svc.Audit(ctx, "", "", "", "auth.login.failed", email, nil)
		return err
	}
	s.Svc.Audit(ctx, "", u.ID, "", "auth.login", email, nil)
	raw, sess, err := s.Svc.CreateSession(ctx, u.ID, s.clientIP(c.R), c.R.UserAgent())
	if err != nil {
		return err
	}
	s.setSessionCookie(c.W, raw, int(core.SessionTTL.Seconds()))
	return c.OK(map[string]any{"user": u, "csrf_token": sess.CSRF})
}

func (s *Server) logout(c *Ctx) error {
	s.Svc.Audit(c.R.Context(), "", c.P.UserID, "", "auth.logout", "", nil)
	s.Svc.DeleteSession(c.R.Context(), c.P.rawCookie)
	s.setSessionCookie(c.W, "", -1)
	return c.OK(map[string]any{"ok": true})
}

// cliLogin exchanges credentials for a personal API token (used by `flutics login`).
func (s *Server) cliLogin(c *Ctx) error {
	var in struct {
		Email, Password, Name, Workspace string
		Days                             int
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	ctx := c.R.Context()
	u, err := s.Svc.Login(ctx, strings.TrimSpace(in.Email), in.Password)
	if err != nil {
		return err
	}
	wsID := ""
	if in.Workspace != "" {
		w, err := s.Svc.GetWorkspace(ctx, in.Workspace)
		if err != nil || !s.Svc.IsMember(ctx, w.ID, u.ID) {
			return &core.Error{Status: 404, Msg: "workspace not found"}
		}
		wsID = w.ID
	}
	name := in.Name
	if name == "" {
		name = "flutics CLI"
	}
	days := in.Days
	if days <= 0 || days > 365 {
		days = 90
	}
	raw, t, err := s.Svc.CreateAPIToken(ctx, u.ID, wsID, name, []string{"*"}, days)
	if err != nil {
		return err
	}
	return c.OK(map[string]any{"token": raw, "info": t, "user": u})
}

func (s *Server) providers(c *Ctx) error {
	rows, err := s.Svc.DB.Query(c.R.Context(), `select w.slug, w.name from flutics.idp_configs c join flutics.workspaces w on w.id = c.workspace_id where c.enabled order by w.name`)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := []map[string]string{}
	for rows.Next() {
		var slug, name string
		rows.Scan(&slug, &name)
		out = append(out, map[string]string{"workspace": slug, "name": name, "url": "/sso/" + slug + "/login"})
	}
	// The instance provider signs people in for every workspace, so it is
	// offered once and first when it is on.
	if inst, err := s.Svc.GetIdP(c.R.Context(), "", false); err == nil && inst.Enabled && inst.Issuer != "" && inst.ClientID != "" {
		out = append([]map[string]string{{"workspace": "", "name": "Single sign-on", "url": "/sso/" + core.InstanceSSOSlug + "/login"}}, out...)
	}
	return c.OK(map[string]any{"password": true, "sso": out})
}

func (s *Server) manifestSchema(c *Ctx) error {
	c.W.Header().Set("Content-Type", "application/schema+json")
	_, err := c.W.Write(manifest.JSONSchema)
	return err
}

func (s *Server) permissionCatalog(c *Ctx) error {
	// "all" stays workspace-only: those are the scopes a role or personal token
	// may hold. Instance scopes are listed apart because only an instance service
	// token may carry them.
	return c.OK(map[string]any{"groups": rbac.Catalog, "all": rbac.All(), "instance": rbac.InstanceScopes})
}

// ---- me ----

func (s *Server) me(c *Ctx) error {
	ctx := c.R.Context()
	u, err := s.Svc.GetUser(ctx, c.P.UserID)
	if err != nil {
		return err
	}
	wss, err := s.Svc.ListUserWorkspaces(ctx, u.ID)
	if err != nil {
		return err
	}
	out := map[string]any{
		"user": u, "workspaces": wss, "prefs": s.Svc.GetPrefs(ctx, u.ID),
		"can_create_workspace": s.Svc.CanCreateWorkspace(ctx, u.ID),
		"content_url":          s.Svc.ContentOrigin(ctx), "toolchain": s.Svc.Cfg.Toolchain,
		"instance_admin": s.Svc.IsInstanceAdmin(ctx, u.ID),
	}
	if ib, err := s.Svc.GetInstanceBranding(ctx); err == nil {
		out["branding"] = s.instanceBrandingView(c, ib)
	}
	out["cell_mode"] = s.Svc.Cfg.Cell.Mode
	out["managed_policy"] = s.Svc.Cfg.Cell.ManagedPolicy
	if s.Svc.Cfg.Cell.Mode || c.P.Kind == "user" {
		if orgPerms, err := rbac.EffectiveOrg(ctx, s.Svc.DB, c.P.UserID); err == nil && orgPerms != nil {
			out["org_permissions"] = orgPerms.List()
		}
	}
	if c.P.Session != nil {
		out["csrf_token"] = c.P.Session.CSRF
	}
	return c.OK(out)
}

func (s *Server) updateMe(c *Ctx) error {
	var in struct{ Name string }
	if err := c.Bind(&in); err != nil {
		return err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || len(name) > 120 {
		return &core.Error{Status: 400, Msg: "name is required"}
	}
	_, err := s.Svc.DB.Exec(c.R.Context(), `update flutics.users set name = $2 where id = $1`, c.P.UserID, name)
	if err != nil {
		return err
	}
	return s.me(c)
}

func (s *Server) changePassword(c *Ctx) error {
	var in struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	ctx := c.R.Context()
	u, err := s.Svc.GetUser(ctx, c.P.UserID)
	if err != nil {
		return err
	}
	if u.PasswordHash != nil {
		ok, err := auth.VerifyPassword(ctx, *u.PasswordHash, in.Current)
		if err != nil {
			if e, mapped := core.AuthPasswordHTTPError(err); mapped {
				return e
			}
			return err
		}
		if !ok {
			return &core.Error{Status: 400, Msg: "current password is incorrect"}
		}
	}
	if err := s.Svc.SetPassword(ctx, u.ID, in.New); err != nil {
		return err
	}
	return c.OK(map[string]any{"ok": true})
}

func (s *Server) putPrefs(c *Ctx) error {
	var in struct {
		Theme            string  `json:"theme"`
		DefaultWorkspace *string `json:"default_workspace"`
		Locale           *string `json:"locale"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	if err := s.Svc.PutPrefs(c.R.Context(), c.P.UserID, in.Theme, in.DefaultWorkspace, in.Locale); err != nil {
		return err
	}
	return c.OK(s.Svc.GetPrefs(c.R.Context(), c.P.UserID))
}

func (s *Server) putNotifyPrefs(c *Ctx) error {
	var in struct {
		Mentions string `json:"notify_mentions"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	if err := s.Svc.PutNotifyMentions(c.R.Context(), c.P.UserID, in.Mentions); err != nil {
		return err
	}
	return c.OK(s.Svc.GetPrefs(c.R.Context(), c.P.UserID))
}

func (s *Server) listTokens(c *Ctx) error {
	ts, err := s.Svc.ListAPITokens(c.R.Context(), c.P.UserID)
	if err != nil {
		return err
	}
	return c.OK(ts)
}

func (s *Server) createToken(c *Ctx) error {
	var in struct {
		Name      string   `json:"name"`
		Workspace string   `json:"workspace"`
		Scopes    []string `json:"scopes"`
		Days      int      `json:"days"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	ctx := c.R.Context()
	if u, err := s.Svc.GetUser(ctx, c.P.UserID); err == nil && u.Kind == "external" {
		return &core.Error{Status: 403, Msg: "API tokens are not available for external users"}
	}
	wsID := ""
	if in.Workspace != "" {
		w, err := s.Svc.GetWorkspace(ctx, in.Workspace)
		if err != nil || !(s.Svc.IsMember(ctx, w.ID, c.P.UserID) || s.Svc.UserHasAnyShareInWorkspace(ctx, w.ID, c.P.UserID)) {
			return &core.Error{Status: 404, Msg: "workspace not found"}
		}
		wsID = w.ID
	}
	raw, t, err := s.Svc.CreateAPIToken(ctx, c.P.UserID, wsID, in.Name, in.Scopes, in.Days)
	if err != nil {
		return err
	}
	return c.JSON(201, map[string]any{"token": raw, "info": t})
}

func (s *Server) revokeToken(c *Ctx) error {
	if err := s.Svc.RevokeAPIToken(c.R.Context(), c.P.UserID, c.Param("id")); err != nil {
		return err
	}
	return c.OK(map[string]any{"ok": true})
}

func (s *Server) revokeCurrentToken(c *Ctx) error {
	if c.P.Kind != "pat" {
		return &core.Error{Status: 403, Msg: "this endpoint requires a personal access token"}
	}
	h := c.R.Header.Get("Authorization")
	raw := strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
	if err := s.Svc.RevokeAPITokenByRaw(c.R.Context(), raw); err != nil {
		return err
	}
	return c.OK(map[string]any{"ok": true})
}

// ---- workspaces ----

func (s *Server) listWorkspaces(c *Ctx) error {
	wss, err := s.Svc.ListUserWorkspaces(c.R.Context(), c.P.UserID)
	if err != nil {
		return err
	}
	// A personal access token sees what it can use: only its bound workspace,
	// with the role's permissions narrowed to the token's scopes.
	if t := c.P.Token; t != nil {
		out := []*core.Workspace{}
		for _, w := range wss {
			if t.WorkspaceID != nil && *t.WorkspaceID != w.ID {
				continue
			}
			set := rbac.Set{}
			for _, p := range w.Perms {
				set[p] = true
			}
			w.Perms = set.Intersect(t.Scopes).List()
			out = append(out, w)
		}
		wss = out
	}
	return c.OK(wss)
}

func (s *Server) createWorkspace(c *Ctx) error {
	var in struct{ Name, Slug string }
	if err := c.Bind(&in); err != nil {
		return err
	}
	ctx := c.R.Context()
	if !s.Svc.CanCreateWorkspace(ctx, c.P.UserID) {
		return core.ErrForbidden
	}
	u, err := s.Svc.GetUser(ctx, c.P.UserID)
	if err != nil {
		return err
	}
	w, err := s.Svc.CreateWorkspace(ctx, u.OrgID, in.Name, in.Slug, u.ID)
	if err != nil {
		return err
	}
	return c.JSON(201, w)
}

func (s *Server) getWorkspace(c *Ctx) error {
	w := *c.WS
	if c.Shared {
		// Share-only principal: no catalog/member/settings detail (spec §8g-1).
		w.Members, w.Groups, w.Apps = 0, 0, 0
		w.Perms = []string{}
		return c.OK(w)
	}
	w.Perms = c.Perms.List()
	b, err := s.Svc.GetWorkspaceBranding(c.R.Context(), w.ID)
	if err != nil {
		return err
	}
	w.Branding = b
	return c.OK(w)
}

func (s *Server) renameWorkspace(c *Ctx) error {
	var in struct{ Name string }
	if err := c.Bind(&in); err != nil {
		return err
	}
	if err := s.Svc.RenameWorkspace(c.R.Context(), c.WS.ID, in.Name); err != nil {
		return err
	}
	return c.OK(map[string]any{"ok": true})
}

func (s *Server) deleteWorkspace(c *Ctx) error {
	if err := s.Svc.DeleteWorkspace(c.R.Context(), c.WS.ID); err != nil {
		return err
	}
	s.Svc.Audit(c.R.Context(), c.WS.ID, c.P.UserID, "", "workspace.delete", c.WS.Slug, map[string]any{"name": c.WS.Name})
	return c.OK(map[string]any{"ok": true})
}

func (s *Server) getLayout(c *Ctx) error {
	return c.OK(s.Svc.GetLayout(c.R.Context(), c.P.UserID, c.WS.ID))
}

func (s *Server) putLayout(c *Ctx) error {
	var in struct {
		Sidebar *[]core.SidebarItem `json:"sidebar"`
		Tabs    *[]string           `json:"tabs"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	ctx := c.R.Context()
	if in.Sidebar != nil {
		if err := s.Svc.PutSidebar(ctx, c.P.UserID, c.WS.ID, *in.Sidebar); err != nil {
			return err
		}
	}
	if in.Tabs != nil {
		if err := s.Svc.PutTabs(ctx, c.P.UserID, c.WS.ID, *in.Tabs); err != nil {
			return err
		}
	}
	return c.OK(s.Svc.GetLayout(ctx, c.P.UserID, c.WS.ID))
}

func (s *Server) audit(c *Ctx) error {
	f := parseAuditFilter(c)
	items, next, err := s.Svc.ListAudit(c.R.Context(), f)
	if err != nil {
		return err
	}
	// Home activity feed expects at, actor, action, target on each row.
	legacy := make([]map[string]any, len(items))
	for i, e := range items {
		legacy[i] = map[string]any{
			"id": e.ID, "at": e.At, "actor": e.Actor, "action": e.Action, "target": e.Target,
			"ip": e.IP, "correlation_id": e.CorrelationID, "meta": e.Meta,
		}
	}
	out := map[string]any{"items": legacy, "next_cursor": next}
	if next == 0 {
		out["next_cursor"] = nil
	}
	return c.OK(out)
}

// ---- apps ----

func (s *Server) listApps(c *Ctx) error {
	apps, err := s.Svc.ListApps(c.R.Context(), c.WS.ID)
	if err != nil {
		return err
	}
	q := strings.ToLower(strings.TrimSpace(c.R.URL.Query().Get("q")))
	if q != "" {
		kept := apps[:0]
		for _, a := range apps {
			if appMatches(q, a.Slug, a.Name, a.Description, a.Category, a.FolderPath) {
				kept = append(kept, a)
			}
		}
		apps = kept
	}
	for _, a := range apps {
		s.decorate(c, a)
	}
	return c.OK(apps)
}

func appMatches(q string, fields ...string) bool {
	for _, f := range fields {
		if strings.Contains(strings.ToLower(f), q) {
			return true
		}
	}
	return false
}

func (s *Server) decorate(c *Ctx, a *core.AppInfo) {
	mine := a.CreatedBy != nil && *a.CreatedBy == c.P.UserID
	a.CanManage = c.Perms.Has(rbac.WorkspacesUpdate) || (mine && c.Perms.Has(rbac.AppsUpdate))
}

func (s *Server) getApp(c *Ctx) error {
	ref, err := s.appInWS(c)
	if err != nil {
		return err
	}
	if err := s.appAccess(c.R.Context(), c.P.UserID, ref, false, c.Perms); err != nil {
		return err
	}
	d, err := s.Svc.GetApp(c.R.Context(), core.WorkspaceID(c.WS.ID), core.AppSlug(c.Param("slug")))
	if err != nil {
		return err
	}
	s.decorate(c, &d.AppInfo)
	return c.OK(d)
}

func (s *Server) validate(c *Ctx) error {
	body, err := readManifestBody(c)
	if err != nil {
		return err
	}
	m, err := manifest.Parse(body)
	if err != nil {
		return c.OK(map[string]any{"ok": false, "errors": []manifest.Issue{{Path: "", Message: err.Error()}}, "warnings": []manifest.Issue{}})
	}
	vr := s.Svc.ValidateManifest(c.R.Context(), c.WS.ID, m)
	out := map[string]any{"ok": vr.OK(), "errors": nonNil(vr.Errors), "warnings": nonNil(vr.Warnings), "manifest": m}
	return c.OK(out)
}

func nonNil(xs []manifest.Issue) []manifest.Issue {
	if xs == nil {
		return []manifest.Issue{}
	}
	return xs
}

// readManifestBody accepts raw YAML or {"manifest": "..."} JSON.
func readManifestBody(c *Ctx) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(c.R.Body, 1<<20))
	if err != nil {
		return nil, &core.Error{Status: 400, Msg: "could not read body"}
	}
	if strings.HasPrefix(c.R.Header.Get("Content-Type"), "application/json") {
		var in struct {
			Manifest string `json:"manifest"`
		}
		if err := json.Unmarshal(b, &in); err != nil {
			return nil, &core.Error{Status: 400, Msg: "invalid JSON body"}
		}
		return []byte(in.Manifest), nil
	}
	return b, nil
}

func formBool(r *http.Request, k string) bool {
	v, _ := strconv.ParseBool(r.FormValue(k))
	return v
}

// publish accepts multipart/form-data: manifest (file or field), bundle (file),
// force, dry_run, git_sha, git_ref, repo_url.
func (s *Server) publish(c *Ctx) error {
	if c.WS == nil {
		return &core.Error{Status: 404, Msg: "workspace not found"}
	}
	r := c.R
	// ponytail: Server.ReadTimeout is short; uploads can be large — match write budget.
	if dl := s.Svc.Cfg.HTTPWriteTimeout; dl > 0 {
		_ = http.NewResponseController(c.W).SetReadDeadline(time.Now().Add(dl))
	}
	if err := r.ParseMultipartForm(maxBody); err != nil {
		return &core.Error{Status: 400, Msg: "expected multipart/form-data with manifest and bundle"}
	}
	man := []byte(r.FormValue("manifest"))
	if f, _, err := r.FormFile("manifest"); err == nil {
		man, _ = io.ReadAll(f)
		f.Close()
	}
	var bundle []byte
	if f, _, err := r.FormFile("bundle"); err == nil {
		bundle, _ = io.ReadAll(f)
		f.Close()
	}
	trigger := "api"
	if c.P.Kind == "pat" {
		trigger = "cli"
	}
	if t := r.FormValue("trigger"); t == "mcp" || t == "git" || t == "cli" {
		trigger = t
	}
	mpVerified, mpErr := s.verifyPublishMarketplace(r.Context(), man, bundle, r.FormValue("marketplace_signature"), r.FormValue("marketplace_kid"))
	if mpErr != nil {
		return mpErr
	}
	res, err := s.Svc.Publish(r.Context(), core.PublishInput{
		WorkspaceID: c.WS.ID, ManifestYAML: man, Bundle: bundle, Force: formBool(r, "force"), DryRun: formBool(r, "dry_run"),
		AllowRawSQL: formBool(r, "allow_raw_sql"), MarketplaceVerified: mpVerified,
		ActorID: c.P.UserID, Perms: c.Perms, Trigger: trigger, GitSHA: r.FormValue("git_sha"), GitRef: r.FormValue("git_ref"), RepoURL: r.FormValue("repo_url"),
	})
	if err == nil {
		s.InvalidateAgentTools()
	}
	return publishResponse(c, res, err)
}

func publishResponse(c *Ctx, res *core.PublishResult, err error) error {
	if err != nil {
		e, ok := core.AsError(err)
		if ok {
			if res != nil {
				body := core.APIErrorBody(e)
				body["result"] = res
				return c.JSON(e.Status, body)
			}
			return c.JSON(e.Status, core.APIErrorBody(e))
		}
		if c.s != nil && c.s.log != nil {
			c.s.log.Error("publish failed", "path", c.R.URL.Path, "err", err)
		}
		return c.JSON(500, core.APIErrorBody(&core.Error{Status: 500, Code: "internal_error", Msg: err.Error()}))
	}
	status := 200
	if res.Created {
		status = 201
	}
	return c.JSON(status, res)
}

func (s *Server) publishDataset(c *Ctx) error {
	body, err := readManifestBody(c)
	if err != nil {
		return err
	}
	m, err := manifest.Parse(body)
	if err != nil {
		return &core.Error{Status: 422, Msg: err.Error()}
	}
	if m.Kind != "dataset" {
		return &core.Error{Status: 422, Msg: "kind must be dataset"}
	}
	force := c.R.URL.Query().Get("force") == "true"
	dry := c.R.URL.Query().Get("dry_run") == "true"
	res, err := s.Svc.Publish(c.R.Context(), core.PublishInput{WorkspaceID: c.WS.ID, ManifestYAML: body, Force: force, DryRun: dry,
		ActorID: c.P.UserID, Perms: c.Perms, Trigger: "api"})
	if err == nil {
		s.InvalidateAgentTools()
	}
	return publishResponse(c, res, err)
}

func (s *Server) appInWS(c *Ctx) (*core.AppRef, error) {
	a, err := s.Svc.FindAppInWorkspace(c.R.Context(), core.WorkspaceID(c.WS.ID), c.Param("slug"))
	if err != nil {
		return nil, core.ErrNotFound
	}
	return a, nil
}

func (s *Server) deleteApp(c *Ctx) error {
	a, err := s.appInWS(c)
	if err != nil {
		return err
	}
	// Builders may delete only their own apps; admins may delete any.
	if !c.Perms.Has(rbac.WorkspacesUpdate) && (a.CreatedBy == nil || *a.CreatedBy != c.P.UserID) {
		return &core.Error{Status: 403, Msg: "you can only delete apps you created"}
	}
	if err := s.Svc.DeleteApp(c.R.Context(), a.ID); err != nil {
		return err
	}
	s.InvalidateAgentTools()
	s.Svc.Audit(c.R.Context(), c.WS.ID, c.P.UserID, "", "app.delete", a.Slug, map[string]any{"name": a.Name})
	s.Svc.Emit(c.R.Context(), c.WS.ID, a.ID, a.Slug, "app.deleted", c.P.UserID, map[string]any{"app": a.Slug, "name": a.Name})
	return c.OK(map[string]any{"ok": true})
}

func (s *Server) appToken(c *Ctx) error {
	a, err := s.appInWS(c)
	if err != nil {
		return err
	}
	if a.Kind != "app" {
		return &core.Error{Status: 400, Msg: "datasets have no runtime"}
	}
	if c.External {
		detail, err := s.Svc.GetApp(c.R.Context(), core.WorkspaceID(c.WS.ID), core.AppSlug(a.Slug))
		if err != nil {
			return err
		}
		if detail.Manifest == nil {
			return &core.Error{Status: 500, Code: "internal_error", Msg: "app manifest missing"}
		}
		if err := s.Svc.CanUseAppShell(c.R.Context(), a.ID, c.P.UserID, detail.Manifest); err != nil {
			return err
		}
	} else if err := s.appAccess(c.R.Context(), c.P.UserID, a, false, c.Perms); err != nil {
		return err
	}
	tok, exp, err := s.Svc.Ring().SignAppTokenWithLinkEpoch(c.P.UserID, a.ID, c.WS.ID, "", s.Svc.SharesEpoch(c.R.Context(), c.WS.ID))
	if err != nil {
		return err
	}
	return c.OK(map[string]any{
		"token": tok, "expires_at": exp, "app_id": a.ID, "version": a.Version, "toolchain": a.Toolchain,
		"api_url": approute.AppAPIBase(s.Svc.PublicShellOrigin(c.R.Context()), c.WS.Slug, a.Slug),
	})
}

type callBody struct {
	Args      map[string]any `json:"args"`
	LinkToken string         `json:"link_token"`
}

func (c *Ctx) args() (map[string]any, error) {
	var b callBody
	dec := json.NewDecoder(io.LimitReader(c.R.Body, 1<<20))
	if err := dec.Decode(&b); err != nil && err != io.EOF {
		return nil, &core.Error{Status: 400, Msg: "invalid JSON body"}
	}
	if b.Args == nil {
		b.Args = map[string]any{}
	}
	return b.Args, nil
}

// argsWithLink returns the call arguments and an optional capability-link token
// carried alongside them (used by the direct public query/action endpoints).
func (c *Ctx) argsWithLink() (map[string]any, string, error) {
	var b callBody
	dec := json.NewDecoder(io.LimitReader(c.R.Body, 1<<20))
	if err := dec.Decode(&b); err != nil && err != io.EOF {
		return nil, "", &core.Error{Status: 400, Msg: "invalid JSON body"}
	}
	if b.Args == nil {
		b.Args = map[string]any{}
	}
	return b.Args, strings.TrimSpace(b.LinkToken), nil
}

func (s *Server) appQuery(c *Ctx) error {
	if c.P.Kind == "app" {
		return s.rtCall(c, false)
	}
	return s.call(c, false)
}

func (s *Server) appAction(c *Ctx) error {
	if c.P.Kind == "app" {
		return s.rtCall(c, true)
	}
	return s.call(c, true)
}

func (s *Server) call(c *Ctx, action bool) error {
	a, err := s.appInWS(c)
	if err != nil {
		return err
	}
	args, err := c.args()
	if err != nil {
		return err
	}
	if err := s.ensureAppRuntimeAccess(c, a, action); err != nil {
		return err
	}
	id, err := s.runtimeIdentity(c, c.WS.ID)
	if err != nil {
		return err
	}
	var res *core.Result
	if action {
		opts := &core.ActionRunOpts{IdempotencyKey: c.R.Header.Get("Idempotency-Key")}
		res, err = s.Svc.RunAction(c.R.Context(), a.ID, c.Param("id"), args, id, opts)
	} else {
		ctx := c.R.Context()
		if c.R.URL.Query().Get("agent") == "true" {
			ctx = core.WithAgentCall(ctx) // set by the MCP client so app agent: none applies
		}
		res, err = s.Svc.RunQuery(ctx, a.ID, c.Param("id"), args, id)
	}
	if err != nil {
		return err
	}
	return c.OK(res)
}

// rt endpoints are called from the sandboxed iframe with a short-lived app token.
func (s *Server) rtQuery(c *Ctx) error  { return s.rtCall(c, false) }
func (s *Server) rtAction(c *Ctx) error { return s.rtCall(c, true) }

func (s *Server) rtAppFromPath(c *Ctx) (*core.AppRef, error) {
	if c.WS == nil {
		return nil, &core.Error{Status: 404, Msg: "not found"}
	}
	a, err := s.Svc.FindAppInWorkspace(c.R.Context(), core.WorkspaceID(c.WS.ID), c.Param("slug"))
	if err != nil {
		return nil, core.ErrNotFound
	}
	if c.P.Kind == "app" && c.P.AppID != a.ID {
		return nil, &core.Error{Status: 403, Msg: "token is not valid for this app"}
	}
	return a, nil
}

func (s *Server) rtCall(c *Ctx, action bool) error {
	ctx := c.R.Context()
	a, err := s.rtAppFromPath(c)
	if err != nil {
		return err
	}
	if c.P.Kind == "app" && c.P.AppID != a.ID {
		return &core.Error{Status: 403, Msg: "token is not valid for this app"}
	}
	if c.P.Token != nil && c.P.Token.WorkspaceID != nil && *c.P.Token.WorkspaceID != a.WorkspaceID {
		return &core.Error{Status: 403, Msg: "token is not valid for this workspace"}
	}
	u, _ := s.Svc.GetUser(ctx, c.P.UserID)
	anon := c.P.UserID == ""
	ext := u != nil && u.Kind == "external"
	if !anon && !ext {
		perms, err := rbac.Effective(ctx, s.Svc.DB, c.P.UserID, a.WorkspaceID)
		if err != nil {
			return err
		}
		if c.P.Token != nil {
			perms = perms.Intersect(c.P.Token.Scopes)
		}
		if err := s.appAccess(ctx, c.P.UserID, a, action, perms); err != nil {
			return err
		}
	}
	rlUser := c.P.UserID
	if rlUser == "" {
		if !s.Svc.Limiter.Allow(c.R.Context(), "pub:rt:"+s.clientIP(c.R), 120, time.Minute) {
			return &core.Error{Status: 429, Code: "rate_limited", Msg: "rate limit exceeded"}
		}
		rlUser = "anon:" + s.clientIP(c.R)
	}
	if !s.Svc.Limiter.Allow(c.R.Context(), "rt:"+rlUser+":"+a.ID, 600, time.Minute) {
		return &core.Error{Status: 429, Code: "rate_limited", Msg: "rate limit exceeded"}
	}
	args, err := c.args()
	if err != nil {
		return err
	}
	var id *core.Identity
	if c.P.UserID == "" {
		id = core.AnonymousIdentity()
	} else {
		u, err := s.Svc.GetUser(ctx, c.P.UserID)
		if err != nil {
			return err
		}
		id, err = s.Svc.LoadIdentityForUser(ctx, u, a.WorkspaceID)
		if err != nil {
			return err
		}
	}
	if id.Kind == "anonymous" && c.P.LinkToken != "" {
		id.LinkToken = c.P.LinkToken
	}
	var res *core.Result
	if action {
		opts := &core.ActionRunOpts{IdempotencyKey: c.R.Header.Get("Idempotency-Key")}
		res, err = s.Svc.RunAction(ctx, a.ID, c.Param("id"), args, id, opts)
	} else {
		res, err = s.Svc.RunQuery(ctx, a.ID, c.Param("id"), args, id)
	}
	if err != nil {
		return err
	}
	return c.OK(res)
}

// ---- grants ----

func (s *Server) listGrants(c *Ctx) error {
	gs, err := s.Svc.ListGrants(c.R.Context(), c.WS.ID, c.WS.Slug, c.P.UserID)
	if err != nil {
		return err
	}
	return c.OK(gs)
}

func (s *Server) decideGrant(c *Ctx) error {
	var in struct{ Status string }
	if err := c.Bind(&in); err != nil {
		return err
	}
	if err := s.Svc.DecideGrant(c.R.Context(), c.Param("id"), c.P.UserID, in.Status); err != nil {
		return err
	}
	return c.OK(map[string]any{"ok": true})
}

func (s *Server) shareExport(c *Ctx) error {
	var in struct{ App, Export, Target string }
	if err := c.Bind(&in); err != nil {
		return err
	}
	a, err := s.Svc.FindAppInWorkspace(c.R.Context(), core.WorkspaceID(c.WS.ID), in.App)
	if err != nil {
		return core.ErrNotFound
	}
	id, err := s.Svc.ShareExport(c.R.Context(), a.ID, in.Export, in.Target, c.P.UserID)
	if err != nil {
		return err
	}
	return c.JSON(201, map[string]any{"id": id})
}
