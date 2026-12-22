import { defineStore } from "pinia";

import { asProblem, type AppProblem } from "@/shared/api/problem";
import { KnownMutationRejection } from "@/shared/api/mutation-rejection";
import { sameSnapshotValue } from "@/shared/lib/snapshot-equality";

import {
  authorizeProviderApiKey,
  createProviderAccount,
  loadProviderAccount,
  loadProviderAccounts,
  loadProviderDefinitions,
  revokeProviderAccount,
  setProviderAccountEnabled,
  pollDeviceAuthorization,
} from "./api";
import {
  accountAllows,
  hasPendingDeviceAuthorization,
  isPendingDeviceAuthorization,
  pageAllowsAccountCreation,
  upsertProviderAccount,
  type ProviderAccount,
  type ProviderAccountCreateInput,
  type ProviderAccountAction,
  type ProviderDefinition,
} from "./model";
import { startProviderLifecycle } from "./lifecycle";
import { requestSignal } from "@/shared/api/client";

const devicePollDelayMs = 4_000;
interface ProvidersState {
  catalogUnavailable: boolean;
  definitions: ProviderDefinition[];
  definitionsNextPageToken: string;
  definitionsLoadingMore: boolean;
  accounts: ProviderAccount[];
  accountsNextPageToken: string;
  pageNextActions: ProviderAccountAction[];
  query: string;
  loading: boolean;
  loadingMore: boolean;
  accountsPageFailed: boolean;
  definitionsPageFailed: boolean;
  busyRefs: string[];
  pollingRefs: string[];
  problem?: AppProblem;
  snapshotAccounts: ProviderAccount[];
  snapshotAccountsNextPageToken: string;
  snapshotDefinitions: ProviderDefinition[];
  snapshotDefinitionsNextPageToken: string;
  snapshotNextActions: ProviderAccountAction[];
  snapshotReady: boolean;
}

function defineProviderAccountsStore(id: string, personal: boolean) {
  const pollTimers = new Map<string, ReturnType<typeof setTimeout>>();
  const pollGenerations = new Map<string, number>();
  const automaticRefreshes = new Map<string, Promise<ProviderAccount>>();
  let loadGeneration = 0;
  let loadController: AbortController | undefined;
  let accountsPage: AbortController | undefined;
  let definitionsPage: AbortController | undefined;
  return defineStore(id, {
    state: (): ProvidersState => ({
      catalogUnavailable: false,
      definitions: [],
      definitionsNextPageToken: "",
      definitionsLoadingMore: false,
      accounts: [],
      accountsNextPageToken: "",
      pageNextActions: [],
      query: "",
      loading: false,
      loadingMore: false,
      accountsPageFailed: false,
      definitionsPageFailed: false,
      busyRefs: [],
      pollingRefs: [],
      problem: undefined,
      snapshotAccounts: [],
      snapshotAccountsNextPageToken: "",
      snapshotDefinitions: [],
      snapshotDefinitionsNextPageToken: "",
      snapshotNextActions: [],
      snapshotReady: false,
    }),
    actions: {
      cancelPages(): void {
        loadGeneration++;
        loadController?.abort();
        accountsPage?.abort();
        definitionsPage?.abort();
        accountsPage = definitionsPage = undefined;
        this.loading = false;
        this.loadingMore = false;
        this.definitionsLoadingMore = false;
        this.accountsPageFailed = false;
        this.definitionsPageFailed = false;
      },
      applyUnavailableCatalog(): void {
        this.cancelPages();
        this.stopAllPolling();
        if (this.accounts.length) this.accounts = [];
        if (this.snapshotAccounts.length) this.snapshotAccounts = [];
        this.accountsNextPageToken = "";
        this.snapshotAccountsNextPageToken = "";
        if (this.pageNextActions.length) this.pageNextActions = [];
        if (this.snapshotNextActions.length) this.snapshotNextActions = [];
        this.snapshotReady = false;
        this.catalogUnavailable = true;
        this.definitionsNextPageToken = "";
      },
      applySnapshot(
        accounts: ProviderAccount[],
        nextPageToken = "",
        nextActions: ProviderAccountAction[] = [],
        definitions?: ProviderDefinition[],
        definitionsNextPageToken = "",
      ): void {
        const accountsChanged = !sameSnapshotValue(
          this.snapshotAccounts,
          accounts,
        );
        const actionsChanged = !sameSnapshotValue(
          this.snapshotNextActions,
          nextActions,
        );
        const definitionsChanged =
          definitions !== undefined &&
          !sameSnapshotValue(this.snapshotDefinitions, definitions);
        if (
          this.snapshotReady &&
          !this.catalogUnavailable &&
          !accountsChanged &&
          !actionsChanged &&
          !definitionsChanged &&
          this.snapshotAccountsNextPageToken === nextPageToken &&
          (definitions === undefined ||
            this.snapshotDefinitionsNextPageToken === definitionsNextPageToken)
        )
          return;
        this.catalogUnavailable = false;
        if (accountsChanged) this.snapshotAccounts = accounts;
        this.snapshotAccountsNextPageToken = nextPageToken;
        if (actionsChanged) this.snapshotNextActions = nextActions;
        this.snapshotReady = true;
        if (definitions) {
          if (definitionsChanged) this.snapshotDefinitions = definitions;
          this.snapshotDefinitionsNextPageToken = definitionsNextPageToken;
        }
        if (!this.query) this.restoreSnapshot();
        else this.resumeDeviceAuthorizationPolling();
      },
      async openCatalog(accountPageSize: number, definitionPageSize: number) {
        if (personal) this.$reset();
        else {
          this.restoreSnapshot();
          if (this.snapshotReady || this.catalogUnavailable) return;
        }
        // Если поток ещё не подключился, используем то же чтение, что для
        // поиска. Оно не подтверждает полномочия для публикации профиля.
        await this.load("", accountPageSize, definitionPageSize);
      },
      restoreSnapshot(): void {
        this.cancelPages();
        this.query = "";
        if (!sameSnapshotValue(this.accounts, this.snapshotAccounts))
          this.accounts = [...this.snapshotAccounts];
        this.accountsNextPageToken = this.snapshotAccountsNextPageToken;
        if (!sameSnapshotValue(this.pageNextActions, this.snapshotNextActions))
          this.pageNextActions = [...this.snapshotNextActions];
        if (!sameSnapshotValue(this.definitions, this.snapshotDefinitions))
          this.definitions = [...this.snapshotDefinitions];
        this.definitionsNextPageToken = this.snapshotDefinitionsNextPageToken;
        this.loading = false;
        this.problem = undefined;
        this.resumeDeviceAuthorizationPolling();
      },
      async refreshPublishedDefinitions(pageSize = 20): Promise<void> {
        // Во время публикации realtime уже мог прислать недоступный маршрут.
        // Старый курсор привязан к прежней версии каталога.
        if (personal || !this.snapshotReady || this.catalogUnavailable) return;
        definitionsPage?.abort();
        return this.readDefinitionsPage(pageSize);
      },
      async loadMoreDefinitions(pageSize = 20): Promise<void> {
        if (
          this.loading ||
          !this.definitionsNextPageToken ||
          this.definitionsLoadingMore
        )
          return;
        return this.readDefinitionsPage(
          pageSize,
          this.definitionsNextPageToken,
        );
      },
      async readDefinitionsPage(
        pageSize: number,
        token?: string,
      ): Promise<void> {
        const controller = new AbortController();
        definitionsPage = controller;
        this.definitionsPageFailed = false;
        this.definitionsLoadingMore = true;
        this.problem = undefined;
        try {
          const page = await loadProviderDefinitions(
            "",
            token,
            requestSignal(controller.signal),
            pageSize,
          );
          if (
            controller.signal.aborted ||
            definitionsPage !== controller ||
            (token && this.definitionsNextPageToken !== token)
          )
            return;
          if (token && page.nextPageToken === token)
            throw new Error("Repeated provider definition cursor");
          if (token) {
            const definitions = new Map(
              this.definitions.map((definition) => [
                definition.key,
                definition,
              ]),
            );
            for (const definition of page.items)
              definitions.set(definition.key, definition);
            this.definitions = [...definitions.values()].sort((left, right) =>
              left.name.localeCompare(right.name, "ru"),
            );
          } else this.definitions = page.items;
          this.definitionsNextPageToken = page.nextPageToken;
          if (!token || !this.query) {
            this.snapshotDefinitions = [...this.definitions];
            this.snapshotDefinitionsNextPageToken = page.nextPageToken;
          }
        } catch (error) {
          if (!controller.signal.aborted) {
            this.definitionsPageFailed = true;
            this.problem = asProblem(error);
          }
        } finally {
          if (definitionsPage === controller) {
            definitionsPage = undefined;
            this.definitionsLoadingMore = false;
          }
        }
      },
      async load(
        query?: string,
        accountPageSize = 20,
        definitionPageSize = 20,
      ): Promise<void> {
        this.cancelPages();
        this.query = (query ?? this.query).trim();
        this.accountsNextPageToken = "";
        this.definitionsNextPageToken = "";
        if (!this.query && this.snapshotReady) {
          this.restoreSnapshot();
          return;
        }
        this.loading = true;
        this.problem = undefined;
        loadController?.abort();
        const controller = new AbortController();
        loadController = controller;
        const generation = ++loadGeneration;
        try {
          const [definitions, accounts] = await Promise.all([
            loadProviderDefinitions(
              "",
              undefined,
              controller.signal,
              definitionPageSize,
            ),
            loadProviderAccounts(
              this.query,
              undefined,
              controller.signal,
              undefined,
              undefined,
              accountPageSize,
              personal,
            ),
          ]);
          if (controller.signal.aborted || generation !== loadGeneration)
            return;
          this.definitions = definitions.items;
          this.definitionsNextPageToken = definitions.nextPageToken;
          this.accounts = accounts.items;
          this.accountsNextPageToken = accounts.nextPageToken;
          this.pageNextActions = accounts.nextActions;
          if (!this.query) {
            this.snapshotDefinitions = [...definitions.items];
            this.snapshotDefinitionsNextPageToken = definitions.nextPageToken;
            this.snapshotAccounts = [...accounts.items];
            this.snapshotAccountsNextPageToken = accounts.nextPageToken;
            this.snapshotNextActions = [...accounts.nextActions];
          }
          this.resumeDeviceAuthorizationPolling();
        } catch (error) {
          if (controller.signal.aborted || generation !== loadGeneration)
            return;
          this.problem = asProblem(error);
        } finally {
          if (generation === loadGeneration) this.loading = false;
          if (loadController === controller) loadController = undefined;
        }
      },
      async loadMore(pageSize = 20): Promise<void> {
        if (this.loading || !this.accountsNextPageToken || this.loadingMore)
          return;
        const controller = new AbortController();
        accountsPage = controller;
        this.accountsPageFailed = false;
        this.loadingMore = true;
        this.problem = undefined;
        const token = this.accountsNextPageToken;
        const generation = loadGeneration;
        const query = this.query;
        try {
          const page = await loadProviderAccounts(
            query,
            token,
            requestSignal(controller.signal),
            undefined,
            undefined,
            pageSize,
            personal,
          );
          if (
            generation !== loadGeneration ||
            query !== this.query ||
            this.accountsNextPageToken !== token ||
            controller.signal.aborted
          )
            return;
          if (page.nextPageToken === token)
            throw new Error("Repeated provider account cursor");
          for (const account of page.items)
            this.accounts = upsertProviderAccount(this.accounts, account);
          this.accountsNextPageToken = page.nextPageToken;
          this.pageNextActions = page.nextActions;
          if (!query) {
            this.snapshotAccounts = [...this.accounts];
            this.snapshotAccountsNextPageToken = page.nextPageToken;
            this.snapshotNextActions = [...page.nextActions];
          }
        } catch (error) {
          if (generation === loadGeneration && query === this.query) {
            this.accountsPageFailed = true;
            this.problem = asProblem(error);
          }
        } finally {
          if (accountsPage === controller) {
            accountsPage = undefined;
            this.loadingMore = false;
          }
        }
      },
      async create(
        input: ProviderAccountCreateInput,
        attemptKey?: string,
      ): Promise<ProviderAccount> {
        if (!pageAllowsAccountCreation(this.pageNextActions))
          throw new Error("Provider account creation is unavailable");
        return this.execute("create", () =>
          createProviderAccount(
            personal ? { ...input, personal: true } : input,
            attemptKey,
          ),
        );
      },
      async startDevice(
        account: ProviderAccount,
        reauthorize = false,
      ): Promise<ProviderAccount> {
        if (!accountAllows(account, "CONFIGURE_CREDENTIAL")) return account;
        const generation = pollGenerations.get(account.ref) ?? 0;
        const updated = await this.execute(account.ref, () =>
          startProviderLifecycle(
            account,
            {
              action:
                reauthorize || account.state === "REAUTHORIZATION_REQUIRED"
                  ? "REAUTHORIZE"
                  : "START_DEVICE",
            },
            window.sessionStorage,
            requestSignal(),
          ).then((result) => result.account),
        );
        if (
          generation === (pollGenerations.get(account.ref) ?? 0) &&
          hasPendingDeviceAuthorization(updated)
        )
          this.schedulePoll(updated.ref);
        return updated;
      },
      async refreshAuthorization(
        account: ProviderAccount,
        background = false,
      ): Promise<ProviderAccount> {
        const automatic = automaticRefreshes.get(account.ref);
        if (automatic) return automatic;
        const pendingDeviceAuthorization =
          hasPendingDeviceAuthorization(account);
        if (
          !pendingDeviceAuthorization &&
          !accountAllows(account, "REFRESH_AUTHORIZATION")
        ) {
          this.stopPolling(account.ref);
          return account;
        }
        const generation = pollGenerations.get(account.ref) ?? 0;
        const request = this.execute(
          account.ref,
          () =>
            pendingDeviceAuthorization
              ? pollDeviceAuthorization(account)
              : startProviderLifecycle(
                  account,
                  { action: "VERIFY" },
                  window.sessionStorage,
                  requestSignal(),
                ).then((result) => result.account),
          background,
        );
        if (background) automaticRefreshes.set(account.ref, request);
        try {
          const updated = await request;
          if (generation === (pollGenerations.get(account.ref) ?? 0)) {
            if (hasPendingDeviceAuthorization(updated))
              this.schedulePoll(updated.ref);
            else this.stopPolling(updated.ref);
          }
          return updated;
        } finally {
          if (background) automaticRefreshes.delete(account.ref);
        }
      },
      async verifyModel(
        account: ProviderAccount,
        modelId: string,
      ): Promise<ProviderAccount> {
        return this.execute(account.ref, async () => {
          const result = await startProviderLifecycle(
            account,
            { action: "VERIFY", modelId },
            window.sessionStorage,
            requestSignal(),
          );
          return result.account;
        });
      },
      async authorizeApiKey(
        account: ProviderAccount,
        apiKey: string,
      ): Promise<ProviderAccount> {
        if (!accountAllows(account, "CONFIGURE_CREDENTIAL")) return account;
        return this.execute(account.ref, () =>
          authorizeProviderApiKey(account, apiKey),
        );
      },
      async setEnabled(
        account: ProviderAccount,
        enabled: boolean,
      ): Promise<ProviderAccount> {
        const action: ProviderAccountAction = enabled ? "ENABLE" : "DISABLE";
        if (!accountAllows(account, action)) return account;
        return this.execute(account.ref, () =>
          setProviderAccountEnabled(account, enabled),
        );
      },
      async revoke(account: ProviderAccount): Promise<ProviderAccount> {
        if (!accountAllows(account, "REVOKE")) return account;
        this.stopPolling(account.ref);
        return this.execute(account.ref, () => revokeProviderAccount(account));
      },
      async remove(account: ProviderAccount): Promise<ProviderAccount> {
        if (!accountAllows(account, "DELETE")) return account;
        this.stopPolling(account.ref);
        return this.execute(account.ref, () =>
          startProviderLifecycle(
            account,
            { action: "DELETE" },
            window.sessionStorage,
            requestSignal(),
          ).then((result) => result.account),
        );
      },
      resumeDeviceAuthorizationPolling(): void {
        const observable = new Set(
          this.accounts
            .filter((account) => hasPendingDeviceAuthorization(account))
            .map((account) => account.ref),
        );
        for (const accountRef of this.pollingRefs) {
          if (!observable.has(accountRef)) this.stopPolling(accountRef);
        }
        for (const account of this.accounts) {
          if (!observable.has(account.ref)) continue;
          this.schedulePoll(
            account.ref,
            isPendingDeviceAuthorization(account) ? devicePollDelayMs : 0,
          );
        }
      },
      schedulePoll(accountRef: string, delayMs = devicePollDelayMs): void {
        const timer = pollTimers.get(accountRef);
        if (timer !== undefined) clearTimeout(timer);
        if (!this.pollingRefs.includes(accountRef))
          this.pollingRefs = [...this.pollingRefs, accountRef];
        pollTimers.set(
          accountRef,
          setTimeout(() => {
            pollTimers.delete(accountRef);
            const account = this.accounts.find(
              (item) => item.ref === accountRef,
            );
            if (!account || !hasPendingDeviceAuthorization(account)) {
              this.stopPolling(accountRef);
              return;
            }
            if (this.busyRefs.includes(accountRef)) {
              this.schedulePoll(accountRef);
              return;
            }
            void this.refreshAuthorization(account, true).catch(() => {
              this.stopPolling(accountRef);
            });
          }, delayMs),
        );
      },
      stopPolling(accountRef: string): void {
        pollGenerations.set(
          accountRef,
          (pollGenerations.get(accountRef) ?? 0) + 1,
        );
        const timer = pollTimers.get(accountRef);
        if (timer !== undefined) clearTimeout(timer);
        pollTimers.delete(accountRef);
        if (this.pollingRefs.includes(accountRef))
          this.pollingRefs = this.pollingRefs.filter(
            (ref) => ref !== accountRef,
          );
      },
      stopAllPolling(): void {
        for (const accountRef of new Set([
          ...this.pollingRefs,
          ...this.busyRefs,
        ]))
          this.stopPolling(accountRef);
      },
      async execute(
        busyRef: string,
        operation: () => Promise<ProviderAccount>,
        background = false,
      ): Promise<ProviderAccount> {
        if (this.busyRefs.includes(busyRef) || automaticRefreshes.has(busyRef))
          throw new Error("Provider account mutation is already in progress");
        if (!background) {
          this.busyRefs = [...this.busyRefs, busyRef];
          this.problem = undefined;
        }
        try {
          const account = await operation();
          const accounts = upsertProviderAccount(this.accounts, account);
          if (!sameSnapshotValue(this.accounts, accounts))
            this.accounts = accounts;
          return account;
        } catch (error) {
          if (error instanceof KnownMutationRejection && error.status === 412) {
            const signal = requestSignal();
            try {
              const current = await loadProviderAccount(busyRef, signal);
              signal.throwIfAborted();
              if (current.ref !== busyRef)
                throw new Error("Provider refresh scope changed");
              this.accounts = upsertProviderAccount(this.accounts, current);
            } catch (refreshError) {
              if (!signal.aborted) {
                this.accounts = this.accounts.filter(
                  (item) => item.ref !== busyRef,
                );
                this.problem = asProblem(refreshError);
              }
              throw refreshError;
            }
          }
          this.problem = asProblem(error);
          throw this.problem;
        } finally {
          if (!background)
            this.busyRefs = this.busyRefs.filter((ref) => ref !== busyRef);
        }
      },
    },
  });
}

export const useProvidersStore = defineProviderAccountsStore(
  "providers",
  false,
);
export const usePersonalProviderAccountsStore = defineProviderAccountsStore(
  "personal-providers",
  true,
);
