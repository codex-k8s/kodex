import {
  githubConfiguredScope,
  type GitHubRepositoryChoice,
  type GitHubScopeKind,
} from "@/shared/api/github-configured-scope";
import { computed, onScopeDispose, ref, watch, type Ref } from "vue";
import {
  commandIntegrationConnection,
  getIntegrationConnection,
  updateIntegrationConnection,
} from "@/shared/api/generated/openapi/sdk.gen";
import type { IntegrationConnection } from "@/shared/api/generated/openapi/types.gen";
import { requestSignal } from "@/shared/api/client";
import { ownerInvalidationSignal } from "@/shared/api/owner-lifetime";
import { etag, mutate } from "@/shared/api/mutation";
import { asProblem, unwrap, type AppProblem } from "@/shared/api/problem";
import { canEditIntegrationConnection } from "./ui/model";
import {
  githubDiscoveryView,
  githubScopeConfiguration,
  toggleGitHubRepository,
} from "./github-repository-scope";

function waitForTest(signal: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => {
      signal.removeEventListener("abort", cancel);
      resolve();
    }, 1000);
    function cancel() {
      clearTimeout(timer);
      const reason: unknown = signal.reason;
      reject(
        reason instanceof Error
          ? reason
          : new DOMException("Connection verification cancelled", "AbortError"),
      );
    }
    if (signal.aborted) cancel();
    else signal.addEventListener("abort", cancel, { once: true });
  });
}

export function useGitHubSharedRepositoryScope(
  connection: Ref<IntegrationConnection>,
  changed: (snapshot: IntegrationConnection) => void,
) {
  const owner = ownerInvalidationSignal();
  const active = ref(!owner.aborted);
  let controller: AbortController | undefined;
  const current = ref(connection.value);
  const busy = ref(false);
  const problem = ref<AppProblem>();
  const saved = ref(false);
  const page = ref<ReturnType<typeof githubDiscoveryView>>();
  const kind = ref<GitHubScopeKind>("ALL_ACCESSIBLE");
  const selected = ref<GitHubRepositoryChoice[]>([]);

  const discoveryVersion = ref<number>();
  const nextDiscoveryPage = computed(() =>
    current.value.version === discoveryVersion.value
      ? page.value?.nextPage
      : undefined,
  );
  function sync(value: IntegrationConnection) {
    discoveryVersion.value = undefined;
    current.value = value;
    const scope = githubConfiguredScope(value.publicConfiguration);
    kind.value = scope.kind;
    selected.value = scope.repositories;
    page.value =
      value.githubDiscovery && githubDiscoveryView(value.githubDiscovery);
  }
  watch(connection, (value) => {
    if (
      !active.value ||
      value === current.value ||
      (value.ref === current.value.ref && value.version < current.value.version)
    )
      return;
    controller?.abort();
    busy.value = false;
    saved.value = false;
    problem.value = undefined;
    sync(value);
  });
  sync(current.value);
  function clear() {
    active.value = false;
    controller?.abort();
    busy.value = false;
    page.value = undefined;
    selected.value = [];
    saved.value = false;
  }
  owner.addEventListener("abort", clear, { once: true });
  onScopeDispose(() => {
    owner.removeEventListener("abort", clear);
    clear();
  });

  async function run(operation: (signal: AbortSignal) => Promise<void>) {
    if (busy.value || owner.aborted) return;
    controller?.abort();
    controller = new AbortController();
    const signal = AbortSignal.any([owner, controller.signal]);
    discoveryVersion.value = undefined;
    busy.value = true;
    problem.value = undefined;
    saved.value = false;
    try {
      await operation(signal);
    } catch (error) {
      if (!signal.aborted) {
        problem.value = asProblem(error);
        page.value = undefined;
        const scope = githubConfiguredScope(current.value.publicConfiguration);
        kind.value = scope.kind;
        selected.value = scope.repositories;
      }
    } finally {
      if (!signal.aborted) busy.value = false;
    }
  }

  function verify(
    snapshot: IntegrationConnection,
    expected: IntegrationConnection,
  ) {
    if (
      snapshot.ref !== expected.ref ||
      snapshot.definitionKey !== "github" ||
      snapshot.credentialPolicy !== "PROJECT_SHARED" ||
      snapshot.version < expected.version
    )
      throw new Error("GitHub service connection context changed");
  }

  function apply(snapshot: IntegrationConnection, signal: AbortSignal) {
    signal.throwIfAborted();
    current.value = snapshot;
    changed(snapshot);
  }

  async function read(ref: string, signal: AbortSignal) {
    return (
      await unwrap(
        getIntegrationConnection({
          path: { connectionRef: ref },
          signal: requestSignal(signal),
        }),
      )
    ).data;
  }

  async function test(
    target: IntegrationConnection,
    cursor: number | undefined,
    signal: AbortSignal,
  ) {
    const receipt = (
      await mutate(
        (headers) =>
          commandIntegrationConnection({
            path: { connectionRef: target.ref },
            body: {
              action: "TEST",
              ...(cursor === undefined ? {} : { githubDiscoveryPage: cursor }),
            },
            headers: { ...headers, "If-Match": etag(target.version) },
            signal: requestSignal(signal),
          }),
        target.version,
      )
    ).data;
    verify(receipt, target);
    if (receipt.version !== target.version + 1 || receipt.state !== "TESTING")
      throw new Error("GitHub service verification receipt is invalid");
    apply(receipt, signal);
    await observeTest(receipt, signal, cursor);
  }

  async function observeTest(
    receipt: IntegrationConnection,
    signal: AbortSignal,
    cursor?: number,
  ) {
    for (let attempt = 0; attempt < 35; attempt++) {
      await waitForTest(signal);
      const observed = await read(receipt.ref, signal);
      verify(observed, receipt);
      if (observed.state === "TESTING" && observed.version === receipt.version)
        continue;
      if (observed.version !== receipt.version + 1)
        throw new Error("GitHub service verification version changed");
      apply(observed, signal);
      if (observed.state !== "CONNECTED")
        throw new Error("GitHub service verification failed");
      const result =
        observed.githubDiscovery &&
        githubDiscoveryView(observed.githubDiscovery);
      if (
        cursor !== undefined &&
        (result?.page !== cursor ||
          (cursor !== 1 && result.identityId !== page.value?.identityId))
      )
        throw new Error("GitHub discovery cursor changed");
      if (result) {
        page.value = result;
        if (cursor !== undefined) discoveryVersion.value = observed.version;
      }
      return;
    }
    throw new Error("GitHub service verification is still pending");
  }

  function resumeVerification() {
    if (current.value.state === "TESTING")
      return run((signal) => observeTest(current.value, signal));
  }
  void resumeVerification();

  const canDiscover = computed(
    () =>
      !busy.value &&
      active.value &&
      current.value.credentialsConfigured &&
      current.value.nextActions.includes("TEST") &&
      current.value.state !== "TESTING",
  );
  const canSave = computed(
    () =>
      !busy.value &&
      active.value &&
      current.value.state === "CONNECTED" &&
      canEditIntegrationConnection(current.value),
  );
  const canVerify = computed(
    () => canDiscover.value && current.value.state !== "CONNECTED",
  );
  return {
    busy,
    problem,
    page,
    selected,
    kind,
    saved,
    canDiscover,
    canSave,
    canVerify,
    resumeVerification,
    current,
    nextDiscoveryPage,
    discover(cursor = 1) {
      if (
        canDiscover.value &&
        (cursor === 1 || (cursor > 1 && cursor === nextDiscoveryPage.value))
      )
        return run((signal) => test(current.value, cursor, signal));
    },
    verifyConnection() {
      if (canVerify.value)
        return run((signal) => test(current.value, undefined, signal));
    },
    toggle(repository: GitHubRepositoryChoice) {
      selected.value = toggleGitHubRepository(selected.value, repository);
    },
    save() {
      if (
        !canSave.value ||
        (kind.value === "SELECTED" && !selected.value.length)
      )
        return;
      return run(async (signal) => {
        const target = current.value;
        const publicConfiguration = githubScopeConfiguration(
          target,
          kind.value,
          selected.value,
        );
        if (
          publicConfiguration.scope_kind ===
            target.publicConfiguration.scope_kind &&
          publicConfiguration.repositories ===
            target.publicConfiguration.repositories
        ) {
          saved.value = true;
          return;
        }
        const updated = (
          await mutate(
            (headers) =>
              updateIntegrationConnection({
                path: { connectionRef: target.ref },
                body: { name: target.name, publicConfiguration },
                headers: { ...headers, "If-Match": etag(target.version) },
                signal: requestSignal(signal),
              }),
            target.version,
          )
        ).data;
        verify(updated, target);
        if (updated.version !== target.version + 1)
          throw new Error("GitHub service scope receipt is invalid");
        apply(updated, signal);
        sync(updated);
        await test(updated, undefined, signal);
        saved.value = true;
      });
    },
  };
}
