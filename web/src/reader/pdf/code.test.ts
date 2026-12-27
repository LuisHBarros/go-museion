import { describe, expect, it } from "vitest";
import { findCode, type Run } from "./code";

const mono = (str: string, x: number, y: number): Run => ({
  str,
  font: "mono",
  x,
  y,
  width: str.length * 6,
  size: 10,
});
const prose = (str: string, x: number, y: number, width = str.length * 4.6): Run => ({
  str,
  font: "serif",
  x,
  y,
  width,
  size: 10,
});
const flagged = (font: string): boolean => font === "mono";
const texts = (runs: Run[], flags = flagged) => findCode(runs, flags).map((code) => code.text);

describe("code in a PDF", () => {
  it("restores indentation, inner gaps and empty lines from positions", () => {
    const runs = [
      prose("The log package shifts bits:", 40, 80),
      mono("const (", 40, 100),
      mono("Ldate = 1 << iota", 64, 112),
      mono("// 1", 190, 112),
      mono(")", 40, 124),
      mono("fmt.Println(Ldate)", 40, 148),
      prose("It prints one.", 40, 172),
    ];
    expect(findCode(runs, flagged)).toEqual([
      {
        text: "const (\n    Ldate = 1 << iota    // 1\n)\n\nfmt.Println(Ldate)",
        x: 40,
        y: 90,
        width: 174,
      },
    ]);
  });
  it("leaves code named inside sentences alone", () => {
    const runs = [
      prose("Call", 40, 100),
      mono("fmt.Println", 62, 100),
      prose("and then", 132, 100),
      mono("os.Exit", 40, 112),
      prose("to stop.", 86, 112),
    ];
    expect(texts(runs)).toEqual([]);
  });
  it("separates listings with prose between them", () => {
    const runs = [
      mono("a := 1", 40, 100),
      mono("b := 2", 40, 112),
      prose("Then add:", 40, 126),
      mono("c := a", 40, 140),
      mono("c += b", 40, 152),
    ];
    expect(texts(runs)).toEqual(["a := 1\nb := 2", "c := a\nc += b"]);
  });
  it("does not copy line numbers set in the text font", () => {
    const runs = [prose("1", 28, 100), mono("a := 1", 40, 100), prose("2", 28, 112), mono("b := 2", 40, 112)];
    expect(texts(runs)).toEqual(["a := 1\nb := 2"]);
  });
  it("measures the letters when the font is not flagged", () => {
    const code = ["if ok {", "return nil", "illicit()", "WMWMWM()"].map((s, i) => mono(s, 40, 100 + 12 * i));
    const words = [80, 95, 60, 120].map((width, i) => prose("Some words here", 40, 200 + 12 * i, width));
    expect(texts([...code, ...words], () => false)).toEqual(["if ok {\nreturn nil\nillicit()\nWMWMWM()"]);
  });
  it("keeps highlighted tokens that share the surrounding code's character grid", () => {
    const key = (str: string, y: number) => ({ ...mono(str, 52, y), font: "bold" });
    const runs = [
      mono("{", 40, 100),
      key('"ready"', 112),
      mono(": true,", 94, 112),
      key('"tries"', 124),
      mono(": 2", 94, 124),
      mono("}", 40, 136),
    ];
    expect(texts(runs)).toEqual(['{\n  "ready": true,\n  "tries": 2\n}']);
  });
  it("copies isolated commands and queries while leaving inline commands and fragments alone", () => {
    const runs = [
      mono("go run ./demo", 52, 100),
      prose("Use", 40, 124),
      mono("go run ./example", 62, 124),
      mono("SELECT name FROM packages;", 52, 148),
      mono("result", 40, 200),
    ];
    expect(texts(runs)).toEqual(["go run ./demo", "SELECT name FROM packages;"]);
  });
  it("does not take full-width Japanese text for code", () => {
    const runs = [0, 1, 2, 3].map((i) => ({ ...mono("吾輩は猫である", 40, 100 + 14 * i), width: 70 }));
    expect(texts(runs)).toEqual([]);
  });
});
