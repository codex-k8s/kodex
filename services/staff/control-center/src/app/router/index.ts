import { createRouter, createWebHistory } from "vue-router";

import {
  clearLazyPageRecovery,
  lazyPage,
  recoverLazyPageNavigation,
} from "./lazy-page";

export const router = createRouter({
  history: createWebHistory(import.meta.env.BASE_URL),
  routes: [
    {
      path: "/context/:kind/:resourceRef",
      name: "context-resource",
      component: lazyPage(() => import("@/pages/ContextResourcePage.vue")),
    },
    {
      path: "/projects/:projectRef/context/:kind/:resourceRef",
      name: "project-context-resource",
      component: lazyPage(() => import("@/pages/ContextResourcePage.vue")),
    },
    {
      path: "/files",
      name: "organization-files",
      component: lazyPage(() => import("@/pages/VfsPage.vue")),
    },
    ...(
      [
        "agents",
        "workflows",
        "automations",
        "environments",
        "secrets",
        "members",
      ] as const
    ).map((kind) => ({
      path: `/${kind}`,
      name: `organization-${kind}`,
      component: lazyPage(() => import("@/pages/OrganizationCatalogPage.vue")),
      props: { kind },
    })),
    {
      path: "/configurations/:kind",
      name: "configuration-catalog",
      component: lazyPage(() => import("@/pages/ConfigurationCatalogPage.vue")),
    },
    {
      path: "/configurations/:kind/:configurationRef",
      name: "configuration",
      component: lazyPage(() => import("@/pages/ConfigurationPage.vue")),
    },
    {
      path: "/",
      name: "home",
      component: lazyPage(() => import("@/pages/HomePage.vue")),
    },
    {
      path: "/chats/kodex",
      name: "chat-kodex",
      component: { render: () => null },
    },
    {
      path: "/projects/:projectRef/chats/assistant",
      name: "chat-project-assistant",
      component: { render: () => null },
      meta: { projectScoped: true },
    },
    {
      path: "/onboarding",
      name: "onboarding",
      component: lazyPage(() => import("@/pages/OnboardingPage.vue")),
    },
    {
      path: "/projects",
      name: "projects",
      component: lazyPage(() => import("@/pages/ProjectsPage.vue")),
    },
    {
      path: "/projects/:projectRef",
      name: "project",
      component: lazyPage(() => import("@/pages/ProjectOverviewPage.vue")),
      meta: { projectScoped: true },
    },
    {
      path: "/projects/:projectRef/agents",
      name: "agents",
      component: lazyPage(() => import("@/pages/AgentsPage.vue")),
      meta: { projectScoped: true },
    },
    {
      path: "/projects/:projectRef/agents/:agentRef",
      name: "agent",
      component: lazyPage(() => import("@/pages/AgentDetailPage.vue")),
      meta: { projectScoped: true },
    },
    {
      path: "/projects/:projectRef/workflows",
      name: "workflows",
      component: lazyPage(() => import("@/pages/WorkflowsPage.vue")),
      meta: { projectScoped: true },
    },
    {
      path: "/projects/:projectRef/workflows/:workflowRef",
      name: "workflow",
      component: lazyPage(() => import("@/pages/WorkflowDetailPage.vue")),
      meta: { projectScoped: true },
    },
    {
      path: "/projects/:projectRef/runs/new",
      name: "new-run",
      component: lazyPage(() => import("@/pages/NewRunPage.vue")),
      meta: { projectScoped: true },
    },
    {
      path: "/projects/:projectRef/runs",
      name: "project-runs",
      component: lazyPage(() => import("@/pages/RunsPage.vue")),
      meta: { projectScoped: true },
    },
    {
      path: "/projects/:projectRef/runs/:runRef",
      name: "project-run",
      component: lazyPage(() => import("@/pages/RunPage.vue")),
      meta: { projectScoped: true },
    },
    {
      path: "/runs",
      name: "runs",
      component: lazyPage(() => import("@/pages/RunsPage.vue")),
    },
    {
      path: "/runs/:runRef",
      name: "run",
      component: lazyPage(() => import("@/pages/RunPage.vue")),
    },
    {
      path: "/projects/:projectRef/files",
      name: "files",
      component: lazyPage(() => import("@/pages/FilesPage.vue")),
      meta: { projectScoped: true },
    },
    {
      path: "/projects/:projectRef/files/trash",
      name: "files-trash",
      component: lazyPage(() => import("@/pages/FilesPage.vue")),
      meta: { projectScoped: true },
    },
    {
      path: "/projects/:projectRef/automations",
      name: "automations",
      component: lazyPage(() => import("@/pages/AutomationsPage.vue")),
      meta: { projectScoped: true },
    },
    {
      path: "/projects/:projectRef/environments",
      name: "runtime-environments",
      component: lazyPage(() => import("@/pages/RuntimeEnvironmentsPage.vue")),
      meta: { projectScoped: true },
    },
    {
      path: "/projects/:projectRef/environments/new",
      name: "runtime-environment-new",
      component: lazyPage(
        () => import("@/pages/RuntimeEnvironmentEditorPage.vue"),
      ),
      meta: { projectScoped: true },
    },
    {
      path: "/projects/:projectRef/environments/:environmentRef",
      name: "runtime-environment",
      component: lazyPage(
        () => import("@/pages/RuntimeEnvironmentEditorPage.vue"),
      ),
      meta: { projectScoped: true },
    },
    {
      path: "/projects/:projectRef/secrets",
      name: "runtime-secrets",
      component: lazyPage(() => import("@/pages/RuntimeSecretsPage.vue")),
      meta: { projectScoped: true },
    },
    {
      path: "/organization/secrets",
      name: "system-runtime-secrets",
      component: lazyPage(() => import("@/pages/RuntimeSecretsPage.vue")),
    },
    {
      path: "/organization/assistant/environment",
      name: "system-assistant-environment",
      component: lazyPage(
        () => import("@/pages/SystemAssistantEnvironmentPage.vue"),
      ),
    },
    {
      path: "/organization/role-images",
      name: "system-role-images",
      component: lazyPage(() => import("@/pages/RoleImagesPage.vue")),
    },
    {
      path: "/organization/role-images/new",
      name: "system-role-image-new",
      component: lazyPage(() => import("@/pages/RoleImageEditorPage.vue")),
    },
    {
      path: "/organization/role-images/:recipeRef",
      name: "system-role-image",
      component: lazyPage(() => import("@/pages/RoleImageEditorPage.vue")),
    },
    {
      path: "/projects/:projectRef/role-images",
      name: "role-images",
      component: lazyPage(() => import("@/pages/RoleImagesPage.vue")),
      meta: { projectScoped: true },
    },
    {
      path: "/projects/:projectRef/role-images/new",
      name: "role-image-new",
      component: lazyPage(() => import("@/pages/RoleImageEditorPage.vue")),
      meta: { projectScoped: true },
    },
    {
      path: "/projects/:projectRef/role-images/:recipeRef",
      name: "role-image",
      component: lazyPage(() => import("@/pages/RoleImageEditorPage.vue")),
      meta: { projectScoped: true },
    },
    {
      path: "/integrations",
      name: "integrations",
      component: lazyPage(() => import("@/pages/IntegrationsPage.vue")),
    },
    {
      path: "/decisions",
      name: "decisions",
      component: lazyPage(() => import("@/pages/DecisionsPage.vue")),
    },
    {
      path: "/administration/access/:section?",
      name: "access",
      component: lazyPage(() => import("@/pages/AccessPage.vue")),
    },
    {
      path: "/projects/:projectRef/members",
      name: "project-access",
      component: lazyPage(() => import("@/pages/AccessPage.vue")),
      meta: { projectScoped: true },
    },
    {
      path: "/administration",
      name: "administration",
      component: lazyPage(() => import("@/pages/AdministrationPage.vue")),
    },
    {
      path: "/administration/providers",
      name: "provider-accounts",
      component: lazyPage(() => import("@/pages/ProviderAccountsPage.vue")),
    },
    {
      path: "/me/model-accounts",
      name: "personal-provider-accounts",
      component: lazyPage(() => import("@/pages/ProviderAccountsPage.vue")),
      props: { personal: true },
    },
    {
      path: "/administration/audit",
      name: "audit",
      component: lazyPage(() => import("@/pages/AuditPage.vue")),
    },
    {
      path: "/auth/callback",
      name: "auth-callback",
      component: lazyPage(
        () => import("@/features/session/AuthCallbackView.vue"),
      ),
      meta: { public: true },
    },
    { path: "/:pathMatch(.*)*", redirect: "/" },
  ],
  scrollBehavior(to, _from, saved) {
    // Редактор открывает вкладку после загрузки и сам прокручивает её к срокам.
    if (to.name === "runtime-environment" && to.hash === "#timeouts")
      return false;
    return saved ?? { top: 0 };
  },
});

router.onError((error, to) => {
  recoverLazyPageNavigation(error, to.fullPath);
});

router.afterEach((to, _from, failure) => {
  if (!failure) clearLazyPageRecovery(to.fullPath);
});

declare module "vue-router" {
  interface RouteMeta {
    public?: boolean;
    projectScoped?: boolean;
  }
}
