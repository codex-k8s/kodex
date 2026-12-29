import { describe, expect, it } from "vitest";
import type { OwnerGate } from "@/shared/api/generated/openapi/types.gen";
import {
  reviewCommentTooLong,
  useTextReview,
  verifiedReviewText,
} from "./text-review";

describe("Точная редакция ответа чата", () => {
  it("считает замечания по символам Unicode, включая эмодзи", () => {
    for (const full of [
      "я".repeat(4000),
      "📝".repeat(4000),
      "я📝".repeat(1999) + "ж!",
    ]) {
      expect(reviewCommentTooLong(full)).toBe(false);
      expect(reviewCommentTooLong(full + "?")).toBe(true);
    }
  });

  it("сверяет последние байты, перевод строки, номер редакции и область чата", async () => {
    const markdown =
      "# Описание\r\n\r\n" +
      "начало ".repeat(1200) +
      "\n\n| заголовок |\n| --- |\n| [ссылка](https://example.invalid) |\r\n";
    const bytes = await crypto.subtle.digest(
      "SHA-256",
      new TextEncoder().encode(markdown),
    );
    const sha256 = Array.from(new Uint8Array(bytes), (b) =>
      b.toString(16).padStart(2, "0"),
    ).join("");
    const review = {
      requestTurnRef: "trn_current",
      sourceTurnRef: "trn_previous",
      sourceMessageRef: "msg_message",
      revision: 1,
      firstLine: 1,
      lastLine: 7,
      sha256,
    };
    const gate: OwnerGate = {
      ref: "gat_review",
      projectRef: "prj_review",
      scopeKind: "PROJECT",
      organizationRef: "org_review",
      runRef: "run_review",
      nodeRef: "nod_review",
      version: 1,
      title: "Предложение",
      contextSummary: "Описание задачи",
      consequencesSummary: "Только текст",
      requestedBy: { displayName: "Сотрудник", ref: "agt_review" },
      state: "OPEN",
      nextActions: ["RESOLVE_GATE"],
      allowedDecisions: ["APPROVE"],
      decisionConsequences: [],
      openedAt: new Date().toISOString(),
      textReview: review,
    };
    const detail = { ...gate, textReview: { ...review, markdown } };
    expect(await verifiedReviewText(gate, detail)).toBe(markdown);
    for (const changed of [
      { ...detail, version: 2 },
      { ...detail, projectRef: "prj_foreign" },
      { ...detail, nextActions: [] },
      { ...detail, textReview: { ...review, markdown: markdown.trimEnd() } },
      { ...detail, textReview: { ...review, markdown, revision: 2 } },
    ]) {
      expect(await verifiedReviewText(gate, changed)).toBeUndefined();
    }
    const { markReview, reviewReady } = useTextReview();
    expect(reviewReady(gate)).toBe(false);
    markReview(gate, true);
    expect(reviewReady(gate)).toBe(true);
    expect(reviewReady({ ...gate, version: 2 })).toBe(false);
    markReview(gate, false);
    expect(reviewReady(gate)).toBe(false);
  });
});
