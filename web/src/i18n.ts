import { messages } from "./messages";
export const languages = { en: "English", pt: "Português", es: "Español" };
type Language = keyof typeof languages;
const key = "museion-language";

export function chooseLanguage(preferences: readonly string[]): Language {
  for (const preference of preferences) {
    const code = preference.toLowerCase().split("-")[0];
    if (code === "pt" || code === "es" || code === "en") return code;
  }
  return "en";
}

function initialLanguage() {
  const preferences = [...(globalThis.navigator?.languages ?? [])];
  try {
    const saved = localStorage.getItem(key);
    if (saved) preferences.unshift(saved);
  } catch {}
  return chooseLanguage(preferences);
}
export const language = initialLanguage();
export const locale = language === "pt" ? "pt-BR" : language;
if (typeof document !== "undefined") document.documentElement.lang = locale;

export function tr(message: keyof typeof messages): string {
  if (language === "en") return message;
  return messages[message][language === "pt" ? 0 : 1];
}
export function bookCount(count: number) {
  return count + " " + tr(count === 1 ? "book" : "books");
}

export function serverMessage(message: string) {
  return Object.hasOwn(messages, message) ? tr(message as keyof typeof messages) : message;
}
export function switchLanguage(code: string) {
  if (!Object.hasOwn(languages, code)) return;
  try {
    localStorage.setItem(key, code);
  } catch {
    return;
  }
  location.reload();
}
