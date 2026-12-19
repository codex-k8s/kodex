// Профиль меняет только параметры поиска в Helm. Реплики и сеть задаёт оператор.
export const searchEngines = {
  bing: "Bing",
  "bing images": "Bing Images",
  yandex: "Yandex",
  "yandex images": "Yandex Images",
  duckduckgo: "DuckDuckGo",
  braveapi: "Brave Search API",
} as const;
export type SearchEngine = keyof typeof searchEngines;
export const searchLanguages = [
  "auto",
  "all",
  "ru",
  "ru-RU",
  "en",
  "en-US",
  "en-GB",
];
export const bingMarkets = ["", "ru-RU", "en-GB", "en-US", "de-DE"];

export function searchProfile(
  engines: readonly SearchEngine[],
  language: string,
  market: string,
  secretRevision: string,
) {
  const sources = [...new Set(engines)];
  if (
    !sources.length ||
    sources.some((source) => !Object.hasOwn(searchEngines, source)) ||
    !searchLanguages.includes(language) ||
    (sources.includes("bing") && !bingMarkets.includes(market)) ||
    (sources.includes("braveapi") && !/^[1-9][0-9]{0,5}$/.test(secretRevision))
  )
    return;
  return {
    searxng: {
      engines: sources,
      // При объединении файлов Helm прежний контакт включил бы Wikipedia независимо от списка.
      contactURL: "",
      defaultLanguage: language,
      bingMarket: sources.includes("bing") ? market : "",
      braveSecret: sources.includes("braveapi")
        ? "kodex-brave-v" + secretRevision
        : "",
    },
  };
}
