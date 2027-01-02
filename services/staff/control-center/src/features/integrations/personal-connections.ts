import { isSSHBrokerDefinition } from "./ssh-identity-setup-context";
import { computed, onScopeDispose, ref } from "vue";
import * as api from "./personal-connections-api";
import {
  personalCredentialDelivery,
  personalCredentialMetadataRefreshRequired,
} from "./credential-delivery";
import type {
  IntegrationConnection,
  PersonalIntegrationConnection,
  PersonalIntegrationCredential,
} from "@/shared/api/generated/openapi/types.gen";
import { ownerInvalidationSignal } from "@/shared/api/owner-lifetime";
import { asProblem, type AppProblem } from "@/shared/api/problem";

export type PersonalConnectionAction = "SAVE" | "TEST" | "REVOKE";
export type PersonalConnectionsAPI = Pick<
  typeof api,
  | "loadPersonalConnections"
  | "createPersonalConnection"
  | "savePersonalConnection"
  | "testPersonalConnection"
  | "readPersonalCheck"
  | "revokePersonalConnection"
>;

export function personalConnectionAllows(
  connection: PersonalIntegrationConnection,
  action: PersonalConnectionAction,
): boolean {
  const credential = connection.credential;
  if (action === "REVOKE")
    return (
      !!credential &&
      credential.credentialConfigured &&
      credential.state !== "REVOKED"
    );
  const delivery = personalCredentialDelivery(connection);
  if (
    !delivery ||
    delivery.kind === "NONE" ||
    connection.policy !== "INITIATOR_REQUIRED" ||
    !connection.available ||
    credential?.state === "CHECKING"
  )
    return false;
  if (
    isSSHBrokerDefinition(connection.definitionKey) &&
    (delivery.kind !== "BROKER_IDENTITY" ||
      delivery.brokerPurpose !== "SSH_TARGET")
  )
    return false;
  if (action === "SAVE")
    return (
      delivery.kind === "TOKEN" &&
      !isSSHBrokerDefinition(connection.definitionKey)
    );
  return (
    connection.enabled &&
    !!credential?.credentialConfigured &&
    credential.state !== "REVOKED" &&
    // Для SSH истекает подтверждение доступа. Повторно проверяем
    // уже сохранённый ключ только по явной команде пользователя.
    (credential.state !== "EXPIRED" ||
      isSSHBrokerDefinition(connection.definitionKey))
  );
}

// Локальный сценарий живёт ровно в текущем owner context. Ключ не попадает в
// Pinia, URL, storage либо recovery metadata; после ошибки нужен свежий readback.
export function usePersonalConnections(
  port: PersonalConnectionsAPI = api,
  setupConnectionRef?: string,
) {
  const items = ref<PersonalIntegrationConnection[]>([]);
  const setupConnection = ref<IntegrationConnection>();
  const query = ref("");
  const nextPageToken = ref("");
  const loading = ref(false);
  const busyRef = ref("");
  const problem = ref<AppProblem>();
  const requiresRefresh = ref(false);
  const credentialValue = ref("");
  const editingRef = ref("");
  const success = ref<PersonalConnectionAction>();
  const owner = ownerInvalidationSignal();
  let controller: AbortController | undefined;
  let generation = 0;
  let disposed = false;
  const inactive = ref(false);
  const cursors = new Set<string>();
  const unconfirmedChecks = ref(new Set<string>());

  // CHECK_REQUIRED бывает и у только что сохранённого ключа. О неудачной
  // проверке сообщаем лишь после наблюдаемого перехода той же привязки.
  function replaceItems(entries: PersonalIntegrationConnection[]) {
    const previous = new Map(
      items.value.map((item) => [item.connectionRef, item.credential]),
    );
    const unconfirmed = new Set<string>();
    for (const { connectionRef, credential } of entries) {
      const prior = previous.get(connectionRef);
      if (
        !prior ||
        credential?.state !== "CHECK_REQUIRED" ||
        !credential.credentialConfigured ||
        credential.connectionVersion !== prior.connectionVersion ||
        credential.bindingRef !== prior.bindingRef ||
        credential.bindingGeneration !== prior.bindingGeneration
      )
        continue;
      if (
        (prior.state === "CHECKING" &&
          credential.version === prior.version + 1) ||
        (prior.version === credential.version &&
          unconfirmedChecks.value.has(connectionRef))
      )
        unconfirmed.add(connectionRef);
    }
    unconfirmedChecks.value = unconfirmed;
    items.value = entries;
  }

  function closeEditor() {
    credentialValue.value = "";
    editingRef.value = "";
  }
  function suspend() {
    if (busyRef.value || loading.value) requiresRefresh.value = true;
    generation++;
    controller?.abort();
    closeEditor();
    busyRef.value = "";
    loading.value = false;
    success.value = undefined;
  }
  function reset() {
    disposed = true;
    inactive.value = true;
    generation++;
    controller?.abort();
    closeEditor();
    replaceItems([]);
    setupConnection.value = undefined;
    nextPageToken.value = "";
    problem.value = undefined;
    busyRef.value = "";
    loading.value = false;
    success.value = undefined;
  }
  owner.addEventListener("abort", reset, { once: true });
  onScopeDispose(() => {
    owner.removeEventListener("abort", reset);
    reset();
  });

  function current(epoch: number) {
    return !disposed && !owner.aborted && epoch === generation;
  }
  function begin() {
    controller?.abort();
    controller = new AbortController();
    return {
      epoch: ++generation,
      signal: AbortSignal.any([owner, controller.signal]),
    };
  }
  async function load(more = false) {
    if (
      disposed ||
      owner.aborted ||
      busyRef.value ||
      (more && (loading.value || !nextPageToken.value))
    )
      return;
    if (!more) closeEditor();
    const token = more ? nextPageToken.value : undefined;
    const operation = begin();
    loading.value = true;
    problem.value = undefined;
    success.value = undefined;
    try {
      const setup = setupConnectionRef
        ? await api.loadPersonalGitHubSetup(
            setupConnectionRef,
            operation.signal,
          )
        : undefined;
      const page =
        setup ??
        (await port.loadPersonalConnections(
          query.value.trim(),
          token,
          operation.signal,
        ));
      if (!current(operation.epoch)) return;
      const entries = more ? [...items.value, ...page.items] : page.items;
      if (
        new Set(entries.map((item) => item.connectionRef)).size !==
          entries.length ||
        (page.nextPageToken &&
          (page.nextPageToken === token ||
            (more && cursors.has(page.nextPageToken))))
      )
        throw new Error("Personal connection cursor sequence is invalid");
      if (!more) cursors.clear();
      if (token) cursors.add(token);
      replaceItems(entries);
      setupConnection.value = setup?.connection;
      nextPageToken.value = page.nextPageToken;
      requiresRefresh.value = false;
    } catch (error) {
      if (current(operation.epoch)) {
        if (setupConnectionRef) {
          replaceItems([]);
          setupConnection.value = undefined;
        }
        problem.value = asProblem(error);
      }
    } finally {
      if (current(operation.epoch)) loading.value = false;
    }
  }
  function edit(connection: PersonalIntegrationConnection) {
    if (
      busyRef.value ||
      loading.value ||
      requiresRefresh.value ||
      !personalConnectionAllows(connection, "SAVE")
    )
      return;
    closeEditor();
    success.value = undefined;
    editingRef.value = connection.connectionRef;
  }
  function apply(
    connection: PersonalIntegrationConnection,
    credential: PersonalIntegrationCredential,
  ) {
    replaceItems(
      items.value.map((item) =>
        item.connectionRef === connection.connectionRef
          ? { ...item, credential }
          : item,
      ),
    );
  }
  async function refreshCheck(connectionRef: string) {
    const connection = items.value.find(
      (item) => item.connectionRef === connectionRef,
    );
    if (
      !connection ||
      connection.credential?.state !== "CHECKING" ||
      disposed ||
      owner.aborted ||
      loading.value ||
      busyRef.value ||
      requiresRefresh.value
    )
      return;
    const operation = begin();
    loading.value = true;
    problem.value = undefined;
    try {
      const latest = await port.readPersonalCheck(
        connection,
        connection.credential,
        operation.signal,
      );
      if (!current(operation.epoch)) return;
      apply(connection, latest);
      if (latest.state !== "CHECKING") success.value = undefined;
    } catch (error) {
      if (current(operation.epoch)) {
        problem.value = asProblem(error);
        success.value = undefined;
        requiresRefresh.value = true;
      }
    } finally {
      if (current(operation.epoch)) loading.value = false;
    }
  }
  async function execute(
    connectionRef: string,
    action: PersonalConnectionAction,
  ) {
    const connection = items.value.find(
      (item) => item.connectionRef === connectionRef,
    );
    if (
      !connection ||
      disposed ||
      owner.aborted ||
      loading.value ||
      busyRef.value ||
      requiresRefresh.value ||
      !personalConnectionAllows(connection, action)
    )
      return;
    if (
      action === "SAVE" &&
      (editingRef.value !== connectionRef ||
        !credentialValue.value.trim() ||
        new TextEncoder().encode(credentialValue.value.trim()).length > 16384)
    )
      return;
    let value = action === "SAVE" ? credentialValue.value : "";
    closeEditor();
    success.value = undefined;
    const operation = begin();
    busyRef.value = connectionRef;
    problem.value = undefined;
    try {
      let credential = connection.credential;
      if (action === "SAVE") {
        if (!credential) {
          credential = await port.createPersonalConnection(
            connection,
            operation.signal,
          );
          if (!current(operation.epoch)) return;
          apply(connection, credential);
        }
        if (
          personalCredentialDelivery({ ...connection, credential })?.kind !==
          "TOKEN"
        ) {
          requiresRefresh.value = true;
          throw new Error(personalCredentialMetadataRefreshRequired);
        }
        credential = await port.savePersonalConnection(
          connection,
          credential,
          value,
          operation.signal,
        );
      } else if (credential) {
        credential =
          action === "TEST"
            ? await port.testPersonalConnection(
                connection,
                credential,
                operation.signal,
              )
            : await port.revokePersonalConnection(
                connection,
                credential,
                operation.signal,
              );
      }
      if (current(operation.epoch) && credential) {
        apply(connection, credential);
        if (!personalCredentialDelivery({ ...connection, credential }))
          requiresRefresh.value = true;
        else success.value = action;
      }
    } catch (error) {
      if (current(operation.epoch)) {
        problem.value = asProblem(error);
        requiresRefresh.value = true;
      }
    } finally {
      value = "";
      if (current(operation.epoch)) busyRef.value = "";
    }
  }
  return {
    items,
    unconfirmedChecks,
    setupConnection,
    query,
    nextPageToken,
    loading,
    busyRef,
    problem,
    requiresRefresh,
    credentialValue,
    editingRef,
    success,
    unavailable: computed(() => inactive.value),
    load,
    edit,
    closeEditor,
    execute,
    refreshCheck,
    suspend,
  };
}
