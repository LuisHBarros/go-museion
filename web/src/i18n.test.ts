import { expect, it } from "vitest";
import { chooseLanguage, serverMessage } from "./i18n";
import { messages } from "./messages";

it("honors the first supported language, including regional variants", () => {
  expect(chooseLanguage(["de-DE", "pt-BR", "es"])).toBe("pt");
  expect(chooseLanguage(["es-MX", "en"])).toBe("es");
  expect(chooseLanguage(["en-GB", "pt"])).toBe("en");
  expect(chooseLanguage(["fr"])).toBe("en");
});
it("has both translations for every English string", () => {
  for (const [key, pair] of Object.entries(messages)) {
    expect(pair, key).toHaveLength(2);
    for (const value of pair) expect(value.trim(), key).not.toBe("");
  }
  expect(serverMessage("Unknown server detail")).toBe("Unknown server detail");
});
