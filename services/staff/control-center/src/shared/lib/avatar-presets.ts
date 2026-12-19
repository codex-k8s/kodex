import { portraits } from "./avatar-portraits";

export type AvatarKind = "agent" | "workflow" | "project" | "kodex" | "user";
export type EditableAvatarKind = Exclude<AvatarKind, "kodex" | "user">;

export interface AvatarPreset {
  id: string;
  source: string;
}

// Только внутренние рисунки. Имена, ссылки и идентификаторы сущностей не попадают в SVG.
function artwork(content: string): string {
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="512" height="512" viewBox="0 0 96 96">${content}</svg>`;
  return `data:image/svg+xml,${encodeURIComponent(svg)}`;
}

export const portraitPresets = portraits.map((content, index) => ({
  id: String(index + 1),
  source: artwork(content),
}));

function icon(color: string, path: string): string {
  return artwork(`<rect width="96" height="96" fill="${color}"/>
    <circle cx="18" cy="5" r="72" fill="white" opacity=".11"/>
    <circle cx="83" cy="90" r="51" fill="#172848" opacity=".12"/>
    <path transform="translate(12 12) scale(3)" d="${path}" fill="none" stroke="#fff" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round"/>`);
}

const palette = [
  "#086c68",
  "#c34924",
  "#9d3767",
  "#225f9b",
  "#6742ab",
  "#256544",
];

function group(id: string, color: number, symbols: Record<string, string>) {
  return {
    id,
    items: Object.entries(symbols).map(([id, path], index) => ({
      id,
      source: icon(
        palette[(color + index) % palette.length] ?? "#225f9b",
        path,
      ),
    })),
  };
}

export const businessGroups = [
  group("accounting", 0, {
    calculator:
      "M5 3H19V21H5ZM8 7H16M8 11h.2M12 11h.2M16 11h.2M8 14.5h.2M12 14.5h.2M16 14.5V18M8 18h.2M12 18h.2",
    bank: "M3 9L12 3L21 9ZM6 12V17M12 12V17M18 12V17M3 20H21",
    wallet:
      "M20 10V7H5a2 2 0 010-4h11v4M3 5v13q0 2 2 2h15v-4M21 11h-5a2.5 2.5 0 000 5h5ZM16 13.5h.1",
    receipt: "M5 21V3H19V21L15.5 18L12 21L8.5 18ZM9 7H15M9 10.5H15M9 14H12",
  }),
  group("sales", 1, {
    cart: "M2 4H5L8 15H18L21 7H6M10 19a1 1 0 11-2 0a1 1 0 012 0M19 19a1 1 0 11-2 0a1 1 0 012 0",
    shop: "M3 10L6 4H18L21 10Q18 15 15 10Q12 15 9 10Q6 15 3 10M5 13V20H19V13M10 20V15H14V20M9 10L10 4M15 10L14 4",
    growth: "M3 17L10 10L14 14L21 6M14 6H21V13",
    discount:
      "M5 19L19 5M10 7a3 3 0 11-6 0a3 3 0 016 0M20 17a3 3 0 11-6 0a3 3 0 016 0",
  }),
  group("marketing", 2, {
    campaign: "M3 9H9L19 4V18L9 14H3ZM9 9V14L11 20H7L5 14M21 10V12",
    target:
      "M20 10A8.5 8.5 0 1114 4M16 11A4.5 4.5 0 1113 8M12 12L19 5M16 8V5L19 2V5H22L19 8Z",
    analytics: "M10 4A8 8 0 1019.9 14H10ZM14 3V10H21Q20 4 14 3Z",
    mail: "M3 6H21V19H3ZM3 6L12 13L21 6",
  }),
  group("logistics", 3, {
    truck:
      "M3 16V6H14V16H9M14 9H18L21 13V16H20M8 17a2.5 2.5 0 11-5 0a2.5 2.5 0 015 0M20 17a2.5 2.5 0 11-5 0a2.5 2.5 0 015 0",
    parcel: "M3 7L12 3L21 7V17L12 21L3 17ZM3 7L12 11L21 7M12 11V21M7 5L16 9V13",
    warehouse: "M3 20V9L12 3L21 9V20H3ZM7 20V11H17V20M7 14H17M7 17H17",
    location:
      "M12 21Q5 15 5 10a7 7 0 1114 0Q19 15 12 21ZM15 10a3 3 0 11-6 0a3 3 0 016 0",
  }),
  group("technology", 4, {
    code: "M7 7L2 12L7 17M17 7L22 12L17 17M14 4L10 20",
    database:
      "M4 7a8 3.5 0 1016 0a8 3.5 0 10-16 0V17a8 3.5 0 1016 0V7M4 12a8 3.5 0 1016 0",
    laptop: "M5 16V5H19V16M4 16H20L22 19H2ZM9 10L11 12L15 8",
    protection: "M12 3L20 6V12Q19 18 12 21Q5 18 4 12V6ZM8 12L11 15L16 9",
  }),
  group("people", 5, {
    team: "M12 8a3.5 3.5 0 11-7 0a3.5 3.5 0 017 0M2 19Q3 14 8.5 14Q14 14 15 19M16 5a3.5 3.5 0 010 7M17 14Q21 15 22 19",
    training: "M2 9L12 4L22 9L12 14ZM6 11V17Q12 21 18 17V11M21 10V16",
    support: "M3 13V11a9 8 0 0118 0V15Q21 21 13 21M3 11H7V17H3ZM21 11H17V17H21",
    calendar: "M4 6H20V20H4ZM8 3V8M16 3V8M4 11H20M9 15L11 17L15 13",
  }),
];

const genericIcons = {
  project: palette.map((color) => icon(color, "M3 6H10L12 9H21V19H3ZM3 11H21")),
  workflow: palette.map((color) =>
    icon(color, "M4 4H10V10H4ZM14 14H20V20H14ZM10 7H17V14M7 10V17H14"),
  ),
};

function indexFor(seed: string, length: number): number {
  let hash = 0;
  for (const char of seed)
    hash = (hash * 31 + (char.codePointAt(0) ?? 0)) >>> 0;
  return hash % length;
}

export function defaultAvatar(
  kind: AvatarKind,
  seed: string,
): string | undefined {
  switch (kind) {
    case "user":
      return undefined;
    case "kodex":
      return "/logo.png";
    case "agent":
      return portraitPresets[indexFor(seed, portraitPresets.length)]?.source;
    default:
      return genericIcons[kind][indexFor(seed, palette.length)];
  }
}

export function randomPortrait(previous?: AvatarPreset): AvatarPreset {
  const choices = portraitPresets.filter((item) => item !== previous);
  const choice = choices[Math.floor(Math.random() * choices.length)];
  if (!choice) throw new Error("No portrait available");
  return choice;
}
