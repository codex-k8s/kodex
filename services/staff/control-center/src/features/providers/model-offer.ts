import type {
  ModelDiscoveryModel,
  ModelDiscoveryTariff,
  ProviderModelOfferSpec,
} from "@/shared/api/generated/openapi/types.gen";

export const priceKinds = [
  "UNKNOWN",
  "METERED",
  "CONDITIONAL",
  "SUBSCRIPTION",
] as const;
export const tariffDirections = [
  "INPUT",
  "OUTPUT",
  "CACHE_READ",
  "CACHE_WRITE",
  "CACHE_STORAGE",
  "REASONING",
  "REQUEST",
] as const;
export const tariffUnits = [
  "MILLION_TOKENS",
  "MILLION_CHARACTERS",
  "IMAGE",
  "MEGAPIXEL",
  "SECOND",
  "MINUTE",
  "THOUSAND_REQUESTS",
] as const;
export const tariffModalities = [
  "text",
  "image",
  "audio",
  "video",
  "web_search",
] as const;

export function newOfferSpec(): ProviderModelOfferSpec {
  return {
    title: "",
    family: "",
    inputModalities: [],
    outputModalities: [],
    tools: "UNKNOWN",
    structuredOutput: "UNKNOWN",
    streaming: "UNKNOWN",
    reasoningEfforts: [],
    pricingKind: "UNKNOWN",
    currency: "",
    tariffs: [],
  };
}

export function importedOfferSpec(
  model: ModelDiscoveryModel,
): ProviderModelOfferSpec {
  const details = model.details;
  return {
    title: model.name,
    family: model.family === "UNKNOWN" ? "" : model.family,
    ...(model.contextKnown ? { contextTokens: model.contextTokens } : {}),
    ...(model.outputKnown ? { outputTokens: model.outputTokens } : {}),
    inputTokens: details?.inputTokens,
    inputModalities: [...model.inputModalities],
    outputModalities: [...model.outputModalities],
    tools: model.tools,
    structuredOutput: details?.structuredOutput ?? "UNKNOWN",
    streaming: "UNKNOWN",
    reasoningEfforts: [...model.reasoningEfforts],
    reasoningBudgetMin: details?.reasoningBudgetMin,
    reasoningBudgetMax: details?.reasoningBudgetMax,
    pricingKind: details?.pricingKind ?? "UNKNOWN",
    currency: details?.tariffs.length ? details.currency : "",
    tariffs: details?.tariffs.map((rate) => ({ ...rate })) ?? [],
  };
}

export function isPriced(kind: ProviderModelOfferSpec["pricingKind"]): boolean {
  return kind === "METERED" || kind === "CONDITIONAL";
}

export function normalizeModelOfferSpec(
  spec: ProviderModelOfferSpec,
): ProviderModelOfferSpec {
  const priced = isPriced(spec.pricingKind);
  return {
    ...spec,
    title: spec.title.trim(),
    family: spec.family.trim(),
    contextTokens: spec.contextTokens || undefined,
    inputTokens: spec.inputTokens || undefined,
    outputTokens: spec.outputTokens || undefined,
    reasoningBudgetMin: spec.reasoningBudgetMin || undefined,
    reasoningBudgetMax: spec.reasoningBudgetMax || undefined,
    currency: priced ? spec.currency.trim().toUpperCase() : "",
    tariffs: priced ? spec.tariffs.map(normalizeTariff) : [],
  };
}

function normalizeTariff(tariff: ModelDiscoveryTariff): ModelDiscoveryTariff {
  return {
    ...tariff,
    amount: tariff.amount.trim(),
    cache: tariff.direction.startsWith("CACHE_")
      ? tariff.cache || "DEFAULT"
      : "",
    ttl: tariff.direction === "CACHE_WRITE" ? tariff.ttl.trim() : "",
  };
}

export function parseOfferValues(input: string): string[] {
  return [
    ...new Set(
      input
        .split(",")
        .map((part) => part.trim())
        .filter(Boolean),
    ),
  ];
}
