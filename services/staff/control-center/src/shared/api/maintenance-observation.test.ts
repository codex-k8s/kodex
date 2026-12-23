import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { MaintenanceState } from "./generated/openapi/types.gen";
import { rememberMaintenanceLink } from "./maintenance-link";
import { acceptMaintenanceRead } from "./maintenance-observation";

const proof = "1".repeat(64);
const now = "2026-12-22T00:00:00Z";
const current: MaintenanceState = {
  enabled: true,
  version: 19,
  channelState: "PROBE_REQUIRED",
  channelFingerprint: proof,
  changedAt: now,
  backup: {
    version: 10,
    step: "CREATING",
    targetSha256: "a".repeat(64),
    offeredUntil: now,
    updatedAt: now,
  },
  availability: {
    version: 23,
    step: "READY",
    planSha256: "b".repeat(64),
    changes: [],
    offeredUntil: now,
    updatedAt: now,
  },
};
const values = new Map<string, string>();
beforeEach(() => {
  values.clear();
  vi.stubGlobal("window", {
    sessionStorage: {
      getItem: (key: string) => values.get(key) ?? null,
      setItem: (key: string, value: string) => values.set(key, value),
      removeItem: (key: string) => values.delete(key),
    },
  });
  rememberMaintenanceLink(proof);
});
afterEach(() => vi.unstubAllGlobals());

it("не переносит операции или их содержимое в хранилище вкладки", () => {
  expect(acceptMaintenanceRead(undefined, current)).toBe(true);
  expect(values.get("kodex.maintenance.versions")).toBe(proof + ".19.10.23");
  rememberMaintenanceLink();
  expect(values.size).toBe(0);
});

it("при перезагрузке учитывает оба счётчика, даже если на время сервер скрыл раздел", () => {
  const { backup, availability } = current;
  if (!backup || !availability) throw new Error("Missing fixture");
  expect(acceptMaintenanceRead(undefined, current)).toBe(true);
  expect(
    acceptMaintenanceRead(current, {
      ...current,
      backup: undefined,
      availability: undefined,
    }),
  ).toBe(true);
  expect(acceptMaintenanceRead(undefined, { ...current, version: 20 })).toBe(
    false,
  );
  expect(
    acceptMaintenanceRead(undefined, {
      ...current,
      backup: { ...backup, version: 9 },
    }),
  ).toBe(false);
  expect(
    acceptMaintenanceRead(undefined, {
      ...current,
      availability: { ...availability, version: 22 },
    }),
  ).toBe(false);
  expect(acceptMaintenanceRead(undefined, current)).toBe(true);
  const other = "3".repeat(64);
  rememberMaintenanceLink(other);
  expect(
    acceptMaintenanceRead(undefined, {
      ...current,
      version: 21,
      channelFingerprint: other,
      backup: { ...backup, version: 1 },
    }),
  ).toBe(true);
});

it("не фиксирует счётчики отклонённого ответа", () => {
  const { backup, availability } = current;
  if (!backup || !availability) throw new Error("Missing fixture");
  expect(
    acceptMaintenanceRead(current, {
      ...current,
      backup: { ...backup, step: "READY" },
      availability: { ...availability, version: 24 },
    }),
  ).toBe(false);
  expect(acceptMaintenanceRead(undefined, current)).toBe(true);
  expect(
    acceptMaintenanceRead(undefined, {
      ...current,
      availability: { ...availability, version: 0 },
    }),
  ).toBe(false);
});

const change = {
  service: "control-plane",
  beforeSeconds: 0,
  afterSeconds: 10,
  status: "PENDING",
} as const;

function proposal(changes: unknown, version = 23): MaintenanceState {
  return {
    ...current,
    availability: {
      ...current.availability,
      version,
      changes,
    } as MaintenanceState["availability"],
  };
}

it("при возврате с обслуживания допускает перестановку, но отклоняет подмену службы повтором", () => {
  const other = { ...change, service: "secret-broker" };
  const initial = proposal([change, other]);
  expect(acceptMaintenanceRead(undefined, initial)).toBe(true);
  expect(acceptMaintenanceRead(initial, proposal([other, change]))).toBe(true);
  expect(acceptMaintenanceRead(initial, proposal([change, change]))).toBe(
    false,
  );
});

it.each([
  { changes: undefined },
  { changes: [null] },
  { changes: [change, change] },
  { changes: [{ ...change, service: "other" }] },
  { changes: [{ ...change, status: "READY" }] },
  { changes: [{ ...change, beforeSeconds: -1 }] },
  { changes: [{ ...change, beforeSeconds: 10 }] },
  { changes: [{ ...change, afterSeconds: 11 }] },
])(
  "отклоняет повреждённый первый план без записи версии, пример $#",
  ({ changes }) => {
    expect(acceptMaintenanceRead(undefined, proposal(changes, 24))).toBe(false);
    expect(acceptMaintenanceRead(undefined, current)).toBe(true);
  },
);

it("не принимает наблюдения по неизвестной службе или пустую строку", () => {
  for (const row of [null, { service: "unknown", status: "READY" }]) {
    expect(
      acceptMaintenanceRead(undefined, {
        ...current,
        services: [row] as MaintenanceState["services"],
      }),
    ).toBe(false);
  }
});
