import type { CSSProperties } from "react";
import "../styles/collections.css";
export function Fan({ urls = [] }: Readonly<{ urls?: (string | undefined)[] }>) {
  const list = urls.length ? urls : [undefined, undefined, undefined];
  return (
    <span className={urls.length ? "fan" : "fan blank"} aria-hidden="true">
      {list.map((url, i) => {
        const at = i - (list.length - 1) / 2;
        const style = { "--at": at } as CSSProperties;
        return urls.length ? (
          <span key={at} className="cover" style={style}>
            {url ? (
              <img width="300" height="450" src={url} loading="lazy" alt="" />
            ) : (
              <span className="plain" />
            )}
          </span>
        ) : (
          <i key={at} style={style} />
        );
      })}
    </span>
  );
}
