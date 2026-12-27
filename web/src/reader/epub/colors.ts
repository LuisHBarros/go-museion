function luminance([r, g, b]: number[]) {
  const linear = (c: number) => (c <= 10 ? c / 3294.6 : ((c / 255 + 0.055) / 1.055) ** 2.4);
  return 0.2126 * linear(r) + 0.7152 * linear(g) + 0.0722 * linear(b);
}

export function readableColor(rgb: number[], paper: string) {
  const dark = paper === "black";
  const lightPaper = paper === "cream" ? [250, 244, 230] : [255, 255, 255];
  const background = luminance(dark ? [17, 18, 18] : lightPaper);
  // Blend only as far toward white or black as needed for normal text.
  for (let step = 0; step <= 100; step++) {
    const mix = rgb.map((channel) => Math.round(channel + (((dark ? 255 : 0) - channel) * step) / 100));
    const ink = luminance(mix);
    if ((Math.max(ink, background) + 0.05) / (Math.min(ink, background) + 0.05) >= 4.5)
      return `rgb(${mix.join(", ")})`;
  }
  return "var(--type)";
}

export function bookColors() {
  const canvas = document.createElement("canvas");
  canvas.width = canvas.height = 1;
  const ctx = canvas.getContext("2d", { willReadFrequently: true });
  const cache = new Map<string, string>();
  return (value: string, paper: string) => {
    if (
      paper === "publisher" ||
      !ctx ||
      /^(inherit|initial|unset|currentcolor|transparent|revert)$/i.test(value)
    )
      return value;
    const key = paper + value;
    const cached = cache.get(key);
    if (cached) return cached;
    ctx.clearRect(0, 0, 1, 1);
    ctx.fillStyle = value;
    ctx.fillRect(0, 0, 1, 1);
    const [r, g, b, a] = ctx.getImageData(0, 0, 1, 1).data;
    if (!a) return value;
    const neutral = Math.max(r, g, b) - Math.min(r, g, b) < 8;
    const result = neutral ? "var(--type)" : readableColor([r, g, b], paper);
    cache.set(key, result);
    return result;
  };
}
