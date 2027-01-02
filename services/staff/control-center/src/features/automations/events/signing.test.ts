import { describe, expect, it } from "vitest";
import { takeSigningMaterial, validDestination } from "./signing";

describe("Подключение получателя", () => {
  it("отделяет точный HTTPS origin от пути отправки", () => {
    const origin = "https://receiver.example.org";
    expect(validDestination(origin, "/hooks/v1/test_2~a")).toBe(true);
    for (const value of [
      "http://receiver.example.org",
      origin + "/",
      origin + ":443",
      origin + "?query",
      origin + "#fragment",
      origin + "/path",
      "https://user@receiver.example.org",
    ])
      expect(validDestination(value, "/")).toBe(false);
    for (const value of [
      "",
      "relative",
      "//else",
      "/a/../b",
      "/a/./b",
      "/a%2fb",
      "/a?q=1",
      "/a#x",
      "/a b",
      "/" + "a".repeat(512),
    ])
      expect(validDestination(origin, value)).toBe(false);
  });
  it("очищает поля при чтении, в том числе при отказе проверки", () => {
    function input(size: number, character: string) {
      return { value: character.repeat(size) } as HTMLInputElement;
    }
    const valid = input(32, "x"),
      token = input(12, "y");
    const result = takeSigningMaterial(valid, token);
    expect(result?.signingKey.length).toBe(32);
    expect(result?.bearerToken?.length).toBe(12);
    expect([valid.value, token.value]).toEqual(["", ""]);
    expect(
      takeSigningMaterial(input(2048, "я"), input(4096, "z")),
    ).toBeDefined();
    expect(
      takeSigningMaterial(input(32, "x"), input(1, "a._~+/-==")),
    ).toBeDefined();
    for (const [signing, bearer] of [
      [input(31, "x"), input(20, "y")],
      [input(32, "x"), input(32, "x")],
      [input(32, "x"), input(40, " ")],
      [input(32, "x"), input(4097, "y")],
      [input(4097, "x"), input(1, "b")],
      [input(2049, "я"), input(32, "y")],
      ...["a=b", "a:b", "=", "Ж", ""].map(
        (value) => [input(32, "x"), input(1, value)] as const,
      ),
    ] as const) {
      expect(takeSigningMaterial(signing, bearer)).toBeUndefined();
      expect([signing.value, bearer.value]).toEqual(["", ""]);
    }
  });
});
