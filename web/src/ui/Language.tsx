import { language, languages, switchLanguage, tr } from "../i18n";

export function Language() {
  return (
    <label className="language-picker">
      <svg
        aria-hidden="true"
        viewBox="0 0 24 24"
        width="18"
        height="18"
        stroke="currentColor"
        fill="none"
        strokeWidth="1.6"
      >
        <circle cx="12" cy="12" r="9.5" />
        <ellipse cx="12" cy="12" rx="4" ry="9.5" />
        <path d="M3 12h18" />
      </svg>
      <select aria-label={tr("Language")} value={language} onChange={(e) => switchLanguage(e.target.value)}>
        {Object.entries(languages).map(([code, label]) => (
          <option key={code} value={code} lang={code}>
            {label}
          </option>
        ))}
      </select>
    </label>
  );
}
