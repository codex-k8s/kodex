// Токены содержат только очищенный текст и разрешённый родителем href.
export type InlineToken = {
  type: "text" | "code" | "strong" | "emphasis" | "link";
  text: string;
  href?: string;
};
