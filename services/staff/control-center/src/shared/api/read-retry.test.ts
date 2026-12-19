import { afterEach, describe, expect, it, vi } from "vitest";

import { AppProblem } from "@/shared/api/problem";

import { readWithRetry } from "./read-retry";
import { resetOwnerRequests } from "./owner-lifetime";

afterEach(() => vi.useRealTimers());

describe("readWithRetry", () => {
  it("не повторяет старое чтение после смены owner", async () => {
    vi.useFakeTimers();
    const request = vi
      .fn<() => Promise<string>>()
      .mockRejectedValue(new TypeError("Failed to fetch"));
    const result = readWithRetry(request, [0, 200]);
    const rejection = expect(result).rejects.toMatchObject({
      name: "OwnerContextChangedError",
    });
    await vi.advanceTimersByTimeAsync(0);
    resetOwnerRequests();
    await vi.runAllTimersAsync();
    await rejection;
    expect(request).toHaveBeenCalledOnce();
  });
  it("повторяет безопасное чтение после временного сетевого сбоя", async () => {
    vi.useFakeTimers();
    const request = vi
      .fn<() => Promise<string>>()
      .mockRejectedValueOnce(new TypeError("Failed to fetch"))
      .mockResolvedValue("ready");

    const result = readWithRetry(request, [0, 200]);
    await vi.runAllTimersAsync();

    await expect(result).resolves.toBe("ready");
    expect(request).toHaveBeenCalledTimes(2);
  });

  it.each([
    ["unauthorized", 401],
    ["forbidden", 403],
  ] as const)("не повторяет HTTP %s", async (kind, status) => {
    const problem = new AppProblem({
      status,
      code: "ACCESS_DENIED",
      retryable: true,
      kind,
    });
    const request = vi.fn<() => Promise<never>>().mockRejectedValue(problem);

    await expect(readWithRetry(request, [0, 1])).rejects.toBe(problem);
    expect(request).toHaveBeenCalledOnce();
  });

  it("возвращает последнюю ошибку после исчерпания bounded retry", async () => {
    vi.useFakeTimers();
    const failure = new TypeError("Failed to fetch");
    const request = vi.fn<() => Promise<never>>().mockRejectedValue(failure);

    const result = readWithRetry(request, [0, 200, 600]);
    const rejection = expect(result).rejects.toMatchObject({
      kind: "unavailable",
      retryable: true,
      status: 0,
    });
    await vi.runAllTimersAsync();

    await rejection;
    expect(request).toHaveBeenCalledTimes(3);
  });

  it("прерывает ожидание следующего чтения вместе с owner scope", async () => {
    vi.useFakeTimers();
    const controller = new AbortController();
    const request = vi
      .fn<() => Promise<string>>()
      .mockRejectedValue(new TypeError("Failed to fetch"));

    const result = readWithRetry(request, [0, 1_500], controller.signal);
    const rejection = expect(result).rejects.toMatchObject({
      name: "AbortError",
    });
    await vi.advanceTimersByTimeAsync(0);
    controller.abort();
    await vi.runAllTimersAsync();

    await rejection;
    expect(request).toHaveBeenCalledOnce();
  });
});

it("пропускает попытки раньше Retry-After и сохраняет общий срок ожидания", async () => {
  vi.useFakeTimers();
  const limited = (retryAfterSeconds: number) =>
    new AppProblem({
      kind: "unavailable",
      code: "RATE_LIMITED",
      status: 429,
      retryable: true,
      retryAfterSeconds,
    });
  const first = limited(1);
  const last = limited(30);
  const read = vi
    .fn<() => Promise<string>>()
    .mockRejectedValueOnce(first)
    .mockRejectedValueOnce(last);
  const result = expect(
    readWithRetry(read, [0, 200, 600, 1500, 3000, 5000]),
  ).rejects.toBe(last);
  await vi.advanceTimersByTimeAsync(2299);
  expect(read).toHaveBeenCalledOnce();
  await vi.advanceTimersByTimeAsync(1);
  await result;
  expect(read).toHaveBeenCalledTimes(2);
  expect(vi.getTimerCount()).toBe(0);
});
