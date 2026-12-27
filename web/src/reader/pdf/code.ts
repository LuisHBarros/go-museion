// A PDF has no notion of code, only of letters at positions. Code is what is set in a
// monospaced font on lines of its own; the positions give back its indentation.
export type Run = { str: string; font: string; x: number; y: number; width: number; size: number };
export type Code = { text: string; x: number; y: number; width: number };
type Line = { y: number; size: number; runs: Run[] };

const end = (run: Run) => run.x + run.width;
const advance = (run: Run) => run.width / run.str.length;
const median = (values: number[]) => values.toSorted((a, b) => a - b)[Math.floor(values.length / 2)];

// Many files (LaTeX ones above all) do not flag their monospaced fonts, so letters are measured too.
function isMonospaced(ratios: number[], flagged: boolean) {
  if (!ratios.length) return flagged;
  const middle = median(ratios);
  // Chinese and Japanese letters are all equally wide too, but they fill a whole square.
  if (middle < 0.4 || middle > 0.8) return false;
  const even = ratios.filter((ratio) => Math.abs(ratio / middle - 1) < 0.02).length;
  return flagged || (ratios.length > 3 && even / ratios.length > 0.8);
}

function monospaced(runs: Run[], flagged: (font: string) => boolean) {
  const fonts = new Map<string, number[]>();
  for (const run of runs) {
    const ratios = fonts.get(run.font) ?? [];
    fonts.set(run.font, ratios);
    if (run.str.length > 3) ratios.push(advance(run) / run.size);
  }
  return new Set(
    [...fonts].filter(([font, ratios]) => isMonospaced(ratios, flagged(font))).map(([font]) => font),
  );
}

function group(runs: Run[]) {
  const lines: Line[] = [];
  for (const run of runs.toSorted((a, b) => a.y - b.y)) {
    const line = lines.at(-1);
    if (line && run.y - line.y < line.size * 0.35) line.runs.push(run);
    else lines.push({ y: run.y, size: run.size, runs: [run] });
  }
  for (const line of lines) line.runs.sort((a, b) => a.x - b.x);
  return lines;
}

// Code named inside a sentence touches the words around it.
function inSentence(line: Line, prose: Run[]) {
  const left = line.runs[0].x;
  const right = Math.max(...line.runs.map(end));
  const near = line.size * 2;
  return prose.some(
    (run) => Math.abs(run.y - line.y) < line.size * 0.35 && run.x < right + near && end(run) > left - near,
  );
}

function continues(previous: Line, line: Line, prose: Run[]) {
  if (line.y - previous.y > previous.size * 4) return false;
  const left = Math.min(previous.runs[0].x, line.runs[0].x);
  const right = Math.max(...[...previous.runs, ...line.runs].map(end));
  return !prose.some((run) => run.y > previous.y && run.y < line.y && run.x < right && end(run) > left);
}

function write(lines: Line[]): Code {
  const x = Math.min(...lines.map((line) => line.runs[0].x));
  const cell = median(lines.flatMap((line) => line.runs.map(advance)));
  const gaps = lines.slice(1).map((line, i) => line.y - lines[i].y);
  const pitch = Math.min(lines[0].size * 1.6, ...gaps);
  let text = "";
  lines.forEach((line, i) => {
    if (i) text += "\n".repeat(Math.max(1, Math.round(gaps[i - 1] / pitch)));
    let row = "";
    for (const run of line.runs) row = row.padEnd(Math.round((run.x - x) / cell)) + run.str;
    text += row.trimEnd();
  });
  const right = Math.max(...lines.flatMap((line) => line.runs.map(end)));
  return { text, x, y: lines[0].y - lines[0].size, width: right - x };
}

export function findCode(all: Run[], flagged: (font: string) => boolean): Code[] {
  const runs = all.filter((run) => run.str.trim() && run.width > 0);
  const fonts = monospaced(runs, flagged);
  // Line numbers and callouts beside the code are not prose.
  const prose = runs.filter((run) => !fonts.has(run.font) && /\p{L}/u.test(run.str));
  const blocks: Line[][] = [];
  for (const line of group(runs.filter((run) => fonts.has(run.font)))) {
    if (inSentence(line, prose)) continue;
    const block = blocks.at(-1);
    const previous = block?.at(-1);
    if (block && previous && continues(previous, line, prose)) block.push(line);
    else blocks.push([line]);
  }
  // A single line is as often the end of a sentence as it is code.
  return blocks.filter((block) => block.length > 1).map(write);
}
