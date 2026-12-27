import { unzipSync } from "fflate";

self.onmessage = ({ data }: MessageEvent<ArrayBuffer>) => {
  let total = 0;
  try {
    const files = unzipSync(new Uint8Array(data), {
      filter(entry) {
        total += entry.originalSize;
        if (total > 512 * 1024 * 1024) throw new Error("This book is too large to unpack.");
        return !entry.name.endsWith("/");
      },
    });
    self.postMessage(files, { transfer: Object.values(files).map((x) => x.buffer) });
  } catch (error) {
    self.postMessage(error instanceof Error ? error.message : "Invalid EPUB archive.");
  }
};
