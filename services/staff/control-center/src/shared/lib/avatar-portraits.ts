// Координаты всех слоёв заданы в квадрате 96×96. За контур круга выходят только фон и плечи.
const haircuts = {
  sweep:
    "M20 48Q13 16 41 12Q58 9 74 5L69 16Q82 22 75 48L69 42L64 27Q53 37 29 36L25 46Z",
  bob: "M19 48Q11 10 48 10Q85 10 76 48L69 45Q67 29 54 25L50 35L47 28Q40 37 26 38L25 48Z",
  curls:
    "M20 47Q8 47 14 35Q6 21 22 20Q20 5 38 11Q46 0 57 11Q73 6 74 21Q89 23 81 36Q87 44 74 49L69 40Q63 43 61 34Q53 41 47 33Q38 41 34 33Q28 40 25 37L24 48Z",
  bun: "M19 49Q8 11 47 11Q86 11 77 48L70 43Q63 39 61 25Q50 37 27 38L25 45Z",
  wave: "M18 48Q11 25 25 20Q39 0 58 13Q80 13 77 49L70 45Q68 32 52 25Q45 44 27 43L25 49Z",
  crop: "M20 47Q14 13 48 13Q81 13 76 47L71 44L68 32Q46 28 28 32L25 45Z",
  fringe:
    "M17 49Q12 11 46 11Q84 9 78 49L71 43L67 36L49 36L44 25L43 36L28 36L25 45Z",
  quiff:
    "M20 48Q15 34 23 24Q7 6 35 13Q49 6 64 10Q80 15 73 24Q81 33 76 48L70 43L66 29Q27 35 29 30L25 43Z",
};
const skinTones = [
  "#ffdeb8",
  "#f7b685",
  "#d88b60",
  "#a76042",
  "#754132",
] as const;
const palettes = {
  aqua: ["#83e3d3", "#115585"],
  melon: ["#ffae9f", "#643584"],
  sky: ["#8ccbf9", "#153575"],
  gold: ["#ffcf68", "#137574"],
  lilac: ["#ccadfa", "#b93459"],
  rose: ["#ffaed3", "#36386b"],
} as const;
const hairColors = {
  black: "#282238",
  brown: "#69372d",
  auburn: "#a83b29",
  honey: "#dc831d",
  blue: "#304a87",
  silver: "#ede7db",
  plum: "#752c67",
  teal: "#126263",
};
type Portrait = [
  palette: keyof typeof palettes,
  skin: 0 | 1 | 2 | 3 | 4,
  color: keyof typeof hairColors,
  cut: keyof typeof haircuts,
  detail: "glasses" | "beard" | "earrings" | "freckles" | "moustache" | "smile",
];
const faces: Portrait[] = [
  ["aqua", 1, "auburn", "wave", "freckles"],
  ["gold", 3, "black", "curls", "glasses"],
  ["sky", 0, "blue", "sweep", "smile"],
  ["melon", 2, "brown", "bun", "earrings"],
  ["lilac", 1, "black", "quiff", "beard"],
  ["rose", 4, "plum", "bob", "earrings"],
  ["gold", 0, "honey", "fringe", "glasses"],
  ["aqua", 2, "black", "crop", "moustache"],
  ["melon", 1, "plum", "bob", "smile"],
  ["sky", 3, "silver", "quiff", "beard"],
  ["rose", 0, "teal", "bun", "glasses"],
  ["lilac", 2, "black", "curls", "earrings"],
  ["sky", 1, "brown", "crop", "freckles"],
  ["gold", 4, "black", "wave", "smile"],
  ["aqua", 0, "blue", "fringe", "earrings"],
  ["lilac", 3, "plum", "bun", "smile"],
  ["rose", 1, "auburn", "curls", "beard"],
  ["melon", 0, "silver", "sweep", "glasses"],
  ["gold", 2, "teal", "quiff", "moustache"],
  ["sky", 1, "honey", "wave", "earrings"],
  ["lilac", 4, "black", "crop", "glasses"],
  ["rose", 2, "brown", "sweep", "beard"],
  ["melon", 0, "auburn", "fringe", "freckles"],
  ["aqua", 3, "black", "bob", "glasses"],
];

function portrait([palette, skin, color, cut, detail]: Portrait): string {
  const [background, shirt] = palettes[palette];
  const face = skinTones[skin];
  const hair = hairColors[color];
  const ink = "#271b2b";
  const back =
    cut === "bun"
      ? '<circle cx="60" cy="17" r="15"/>'
      : cut === "wave"
        ? '<path d="M17 40Q19 27 46 27Q80 26 78 45Q76 56 83 63Q90 82 66 83H29Q4 81 13 64Q20 52 17 40"/>'
        : cut === "bob" || cut === "fringe"
          ? '<rect x="17" y="33" width="62" height="43" rx="14"/>'
          : "";
  const beard =
    detail === "beard"
      ? `<path fill="${hair}" d="M24 46L31 57Q48 53 65 57L72 46Q71 76 48 76Q25 76 24 46"/>`
      : "";
  const smile =
    detail === "beard" || detail === "smile"
      ? '<path fill="white" d="M39 59Q48 61 57 59Q55 67 48 67Q41 67 39 59"/>'
      : `<path fill="none" stroke="${ink}" stroke-width="2.5" stroke-linecap="round" d="M42 60Q48 65 54 60"/>`;
  const accessory =
    detail === "glasses"
      ? `<g fill="none" stroke="${ink}" stroke-width="2.5"><circle cx="37" cy="48" r="9"/><circle cx="59" cy="48" r="9"/><path d="M46 47Q48 45 50 47M23 45L28 46M68 46L73 45"/></g>`
      : detail === "earrings"
        ? '<g fill="#ffdb58" stroke="#fff5c3"><circle cx="21" cy="57" r="3.5"/><circle cx="75" cy="57" r="3.5"/></g>'
        : detail === "moustache"
          ? `<path fill="${hair}" d="M48 56Q39 52 33 60Q42 63 48 58Q54 63 63 60Q57 52 48 56"/>`
          : detail === "freckles"
            ? '<path d="M30 53h1m3 2h1m3-2h1m18 0h1m3 2h1m3-2h1" stroke="#b65c42" stroke-width="2" stroke-linecap="round"/>'
            : "";
  return `<rect width="96" height="96" fill="${background}"/>
    <circle cx="17" cy="13" r="51" fill="white" opacity=".18"/>
    <g fill="${hair}">${back}</g>
    <path d="M9 96Q14 76 48 76T87 96" fill="${shirt}"/>
    <path d="M31 78L48 92L65 78L56 75H40Z" fill="#fff" opacity=".92"/>
    <path d="M39 66H57V78Q48 89 39 78Z" fill="${face}"/>
    <path d="M39 66H57V76Q48 81 39 76Z" fill="${ink}" opacity=".18"/>
    <g fill="${face}">
      <circle cx="23" cy="48" r="7"/><circle cx="73" cy="48" r="7"/>
      <rect x="24" y="18" width="48" height="56" rx="24"/>
    </g>
    <path d="${haircuts[cut]}" fill="${hair}"/>
    <path d="M31 23Q38 17 49 17" stroke="white" opacity=".19" stroke-width="4" stroke-linecap="round" fill="none"/>
    <path d="M33 40Q37 38 41 40M55 40Q59 38 63 40" fill="none" stroke="${ink}" stroke-width="2.3" stroke-linecap="round"/>
    <g fill="${ink}"><ellipse cx="37" cy="47" rx="2.9" ry="3.9"/><ellipse cx="59" cy="47" rx="2.9" ry="3.9"/></g>
    <g fill="white"><circle cx="38" cy="46" r="1"/><circle cx="60" cy="46" r="1"/></g>
    <path d="M48 49L46 54H50" stroke="${ink}" opacity=".25" stroke-linejoin="round" fill="none" stroke-width="2"/>
    <path d="M31 54h5m24 0h5" stroke="#f55059" stroke-width="5" stroke-linecap="round" opacity=".35"/>
    ${beard}${smile}${accessory}`;
}
export const portraits = faces.map(portrait);
