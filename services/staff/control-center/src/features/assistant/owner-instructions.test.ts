import { expect, it } from "vitest";
import type { SystemAssistant } from "@/shared/api/generated/openapi/types.gen";
import { useOwnerInstructions } from "./owner-instructions";

it("считает байты до удаления пробелов и удерживает исходную версию до нового открытия", () => {
  const editor = useOwnerInstructions();
  const assistant = {
    ref: "ast_fixture",
    version: 3,
    ownerInstructions: "Текст",
  } as SystemAssistant;
  expect(editor.valid.value).toBe(false);
  editor.reset(assistant);
  assistant.version = 5;
  editor.text.value = "а".repeat(9998) + "🔎";
  expect(editor.bytes.value).toBe(20000);
  expect(editor.valid.value).toBe(true);
  editor.text.value += " ";
  expect(editor.valid.value).toBe(false);
  expect(editor.source.value?.version).toBe(3);
  editor.reset(assistant);
  expect(editor.text.value).toBe("Текст");
  expect(editor.source.value?.version).toBe(5);
  editor.reset();
  expect(editor.valid.value).toBe(false);
  expect(editor.text.value).toBe("");
});
