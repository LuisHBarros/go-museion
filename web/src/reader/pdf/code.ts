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
  const fonts = new Map<string, Map<string, number>>();
  for (const run of runs) {
    const samples = fonts.get(run.font) ?? new Map<string, number>();
    fonts.set(run.font, samples);
    if (run.str.trim().length > 1) samples.set(run.str.trim(), advance(run) / run.size);
  }
  return new Set(
    [...fonts]
      .filter(([font, samples]) => {
        const long = [...samples].filter(([text]) => text.length > 3).map(([, ratio]) => ratio);
        return isMonospaced(long.length > 3 ? long : [...samples.values()], flagged(font));
      })
      .map(([font]) => font),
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

function sharesGrid(run: Run, other: Run) {
  const cell = advance(other);
  const offset = (run.x - other.x) / cell;
  const gap = Math.max(run.x - end(other), other.x - end(run));
  return (
    gap < cell * 3 &&
    Math.abs(run.size / other.size - 1) < 0.05 &&
    Math.abs(advance(run) / cell - 1) < 0.025 &&
    Math.abs(offset - Math.round(offset)) < 0.2
  );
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

function rightEdge(line: Line) {
  return Math.max(...line.runs.map(end));
}

function centered(lines: Line[], cell: number) {
  if (lines.length < 3) return false;
  const starts = lines.map((line) => line.runs[0].x);
  const centers = lines.map((line, i) => (starts[i] + rightEdge(line)) / 2);
  return (
    Math.max(...starts) - Math.min(...starts) > cell * 2 && Math.max(...centers) - Math.min(...centers) < cell
  );
}

function write(lines: Line[]): Code {
  const x = Math.min(...lines.map((line) => line.runs[0].x));
  const cell = median(lines.flatMap((line) => line.runs.map(advance)));
  const center = centered(lines, cell);
  const gaps = lines.slice(1).map((line, i) => line.y - lines[i].y);
  const pitch = Math.min(lines[0].size * 1.6, ...gaps);
  let text = "";
  lines.forEach((line, i) => {
    if (i) text += "\n".repeat(Math.max(1, Math.round(gaps[i - 1] / pitch)));
    const left = center ? line.runs[0].x : x;
    let row = "";
    for (const run of line.runs) row = row.padEnd(Math.round((run.x - left) / cell)) + run.str;
    text += row.trimEnd();
  });
  const right = Math.max(...lines.map(rightEdge));
  return { text, x, y: lines[0].y - lines[0].size, width: right - x };
}

function standalone(text: string) {
  return (
    /^(?:\$\s+\S|go\s+(?:run|build|test|install|mod|fmt|vet|get)\s+\S)/.test(text) ||
    /^(?:SELECT\b.+\bFROM\s+\S|INSERT\s+INTO\s+\S|UPDATE\b.+\bSET\s+\S|DELETE\s+FROM\s+\S|CREATE\s+(?:TABLE|INDEX|VIEW)\s+\S)/i.test(
      text,
    )
  );
}

export function findCode(all: Run[], flagged: (font: string) => boolean): Code[] {
  const runs = all.filter((run) => run.str.trim() && run.width > 0);
  const fonts = monospaced(runs, flagged);
  const prose: Run[] = [];
  const lines: Line[] = [];
  for (const line of group(runs)) {
    const known = line.runs.filter((run) => fonts.has(run.font));
    const code = line.runs.filter(
      (run) => fonts.has(run.font) || known.some((other) => sharesGrid(run, other)),
    );
    if (code.length) lines.push({ ...line, size: code[0].size, y: code[0].y, runs: code });
    // Line numbers and callouts beside the code are not prose.
    for (const run of line.runs) if (!code.includes(run) && /\p{L}/u.test(run.str)) prose.push(run);
  }
  const blocks: Line[][] = [];
  for (const line of lines) {
    if (inSentence(line, prose)) continue;
    const block = blocks.at(-1);
    const previous = block?.at(-1);
    if (block && previous && continues(previous, line, prose)) block.push(line);
    else blocks.push([line]);
  }
  // An isolated expression can be a wrapped sentence. Single lines need recognizable syntax.
  return blocks.flatMap((block) => {
    const code = write(block);
    return block.length > 1 || standalone(code.text.trim()) ? [code] : [];
  });
}
