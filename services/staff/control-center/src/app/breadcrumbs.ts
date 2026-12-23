export interface Breadcrumb {
  label: string;
  path?: string;
}

export interface BreadcrumbLabels {
  home: string;
  onboarding: string;
  projects: string;
  project: string;
  agents: string;
  agent: string;
  workflows: string;
  workflow: string;
  newRun: string;
  runs: string;
  run: string;
  files: string;
  filesTrash: string;
  skills: string;
  skill: string;
  newSkill: string;
  memory: string;
  memoryEntry: string;
  newMemory: string;
  automations: string;
  environments: string;
  environment: string;
  newEnvironment: string;
  secrets: string;
  organizationSecrets: string;
  assistantEnvironment: string;
  members: string;
  roleImages: string;
  organizationImages: string;
  roleImage: string;
  roleImageEditor: string;
  newRoleImage: string;
  integrations: string;
  decisions: string;
  administration: string;
  providers: string;
  personalProviders: string;
  access: string;
  audit: string;
}

export interface BreadcrumbContext {
  fileFolder?: string;
  fileReturn?: string;
  routeName?: string;
  project?: { ref: string; name: string };
  agentName?: string;
  workflowName?: string;
  runName?: string;
  environmentName?: string;
  integrationDefinition?: boolean;
  configurationKindName?: string;
  contextResourceKind?: "skills" | "memory";
  contextResourceNew?: boolean;
}

function current(label: string): Breadcrumb {
  return { label };
}

function projectTrail(
  context: BreadcrumbContext,
  labels: BreadcrumbLabels,
): Breadcrumb[] {
  const result: Breadcrumb[] = [{ label: labels.projects, path: "/projects" }];
  if (context.project) {
    result.push({
      label: context.project.name,
      path: `/projects/${encodeURIComponent(context.project.ref)}`,
    });
  } else {
    result.push({ label: labels.project, path: "/projects" });
  }
  return result;
}

export function buildBreadcrumbs(
  context: BreadcrumbContext,
  labels: BreadcrumbLabels,
): Breadcrumb[] {
  const project = projectTrail(context, labels);
  switch (context.routeName) {
    case "home":
      return [current(labels.home)];
    case "onboarding":
      return [current(labels.onboarding)];
    case "projects":
      return [current(labels.projects)];
    case "organization-agents":
      return [current(labels.agents)];
    case "organization-workflows":
      return [current(labels.workflows)];
    case "organization-automations":
      return [current(labels.automations)];
    case "organization-environments":
      return [current(labels.environments)];
    case "organization-secrets":
      return [current(labels.secrets)];
    case "organization-members":
      return [current(labels.members)];
    case "organization-files":
      return [current(labels.files)];
    case "configuration-catalog":
    case "configuration":
      if (context.integrationDefinition) {
        return [
          { label: labels.integrations, path: "/integrations?section=catalog" },
          current(context.configurationKindName ?? labels.integrations),
        ];
      }
      return [
        { label: labels.administration, path: "/administration" },
        current(context.configurationKindName ?? labels.administration),
      ];
    case "project":
      return project.map((item, index) =>
        index === project.length - 1 ? current(item.label) : item,
      );
    case "agents":
      return [...project, current(labels.agents)];
    case "agent":
      return [
        ...project,
        {
          label: labels.agents,
          path: context.project
            ? `/projects/${encodeURIComponent(context.project.ref)}/agents`
            : "/projects",
        },
        current(context.agentName ?? labels.agent),
      ];
    case "workflows":
      return [...project, current(labels.workflows)];
    case "workflow":
      return [
        ...project,
        {
          label: labels.workflows,
          path: context.project
            ? `/projects/${encodeURIComponent(context.project.ref)}/workflows`
            : "/projects",
        },
        current(context.workflowName ?? labels.workflow),
      ];
    case "new-run":
      return [
        ...project,
        {
          label: labels.runs,
          path: context.project
            ? `/projects/${encodeURIComponent(context.project.ref)}/runs`
            : "/runs",
        },
        current(labels.newRun),
      ];
    case "project-runs":
      return [...project, current(labels.runs)];
    case "runs":
      return [current(labels.runs)];
    case "run":
      return [
        { label: labels.runs, path: "/runs" },
        current(context.runName ?? labels.run),
      ];
    case "project-run":
      return [
        ...project,
        {
          label: labels.runs,
          path: context.project
            ? `/projects/${encodeURIComponent(context.project.ref)}/runs`
            : "/runs",
        },
        current(context.runName ?? labels.run),
      ];
    case "files": {
      if (!context.project || !context.fileFolder)
        return [...project, current(labels.files)];
      const root = "/projects/" + context.project.ref + "/files";
      let folder = root;
      const nodes = [...project, current(labels.files)];
      for (const part of context.fileFolder
        .slice(root.length + 1)
        .split("/")
        .filter(Boolean)) {
        const params = new URLSearchParams({ view: "artifacts", folder });
        if (context.fileReturn) params.set("vfsReturn", context.fileReturn);
        const parent = nodes.at(-1);
        if (parent) parent.path = root + "?" + params.toString();
        folder += "/" + part;
        nodes.push(current(part.slice(4)));
      }
      return nodes;
    }
    case "files-trash":
      return [
        ...project,
        {
          label: labels.files,
          path: context.project
            ? `/projects/${encodeURIComponent(context.project.ref)}/files`
            : "/projects",
        },
        current(labels.filesTrash),
      ];
    case "context-resource":
    case "project-context-resource": {
      const isSkill = context.contextResourceKind === "skills";
      const catalog = isSkill ? labels.skills : labels.memory;
      const entity = isSkill
        ? context.contextResourceNew
          ? labels.newSkill
          : labels.skill
        : context.contextResourceNew
          ? labels.newMemory
          : labels.memoryEntry;
      const catalogPath = context.project
        ? `/projects/${encodeURIComponent(context.project.ref)}/files?view=${isSkill ? "skills" : "memory"}`
        : `/files?view=${isSkill ? "skills" : "memory"}`;
      return [
        ...(context.project ? project : []),
        {
          label: labels.files,
          path: context.project
            ? `/projects/${encodeURIComponent(context.project.ref)}/files`
            : "/files",
        },
        { label: catalog, path: catalogPath },
        current(entity),
      ];
    }
    case "automations":
      return [...project, current(labels.automations)];
    case "runtime-environments":
      return [...project, current(labels.environments)];
    case "runtime-environment-new":
      return [
        ...project,
        {
          label: labels.environments,
          path: context.project
            ? `/projects/${encodeURIComponent(context.project.ref)}/environments`
            : "/projects",
        },
        current(labels.newEnvironment),
      ];
    case "runtime-environment":
      return [
        ...project,
        {
          label: labels.environments,
          path: context.project
            ? `/projects/${encodeURIComponent(context.project.ref)}/environments`
            : "/projects",
        },
        current(context.environmentName ?? labels.environment),
      ];
    case "runtime-secrets":
      return [...project, current(labels.secrets)];
    case "system-runtime-secrets":
      return [current(labels.organizationSecrets)];
    case "system-assistant-environment":
      return [current(labels.assistantEnvironment)];
    case "system-role-images":
      return [current(labels.organizationImages)];
    case "system-role-image-new":
    case "system-role-image":
      return [
        { label: labels.organizationImages, path: "/organization/role-images" },
        current(
          context.routeName === "system-role-image-new"
            ? labels.newRoleImage
            : labels.roleImageEditor,
        ),
      ];
    case "role-images":
      return [...project, current(labels.roleImages)];
    case "role-image-new":
      return [
        ...project,
        {
          label: labels.roleImages,
          path: context.project
            ? `/projects/${encodeURIComponent(context.project.ref)}/role-images`
            : "/projects",
        },
        current(labels.newRoleImage),
      ];
    case "role-image":
      return [
        ...project,
        {
          label: labels.roleImages,
          path: context.project
            ? `/projects/${encodeURIComponent(context.project.ref)}/role-images`
            : "/projects",
        },
        current(labels.roleImage),
      ];
    case "integrations":
      return [current(labels.integrations)];
    case "decisions":
      return [current(labels.decisions)];
    case "access":
      return [
        { label: labels.administration, path: "/administration" },
        current(labels.access),
      ];
    case "project-access":
      return [...project, current(labels.access)];
    case "administration":
      return [current(labels.administration)];
    case "provider-accounts":
      return [
        { label: labels.administration, path: "/administration" },
        current(labels.providers),
      ];
    case "personal-provider-accounts":
      return [current(labels.personalProviders)];
    case "audit":
      return [
        { label: labels.administration, path: "/administration" },
        current(labels.audit),
      ];
    default:
      return [current(labels.home)];
  }
}
