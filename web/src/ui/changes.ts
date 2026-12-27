import { queryClient } from "../api/client";
import { refresh, report } from "./data";

// Replay edits over the last acknowledged value. Undoing one failed request must
// preserve later clicks, even when the next request has already been queued.
export class Edits<T> {
  readonly pending: ((data: T) => T)[] = [];
  tail = Promise.resolve();
  constructor(
    public base: T,
    private readonly publish: (data: T) => void,
  ) {}
  render() {
    this.publish(this.pending.reduce((data, apply) => apply(data), this.base));
  }
  push(apply: (data: T) => T, save: (data: T) => Promise<unknown>, failed: (e: unknown) => void) {
    this.pending.push(apply);
    this.render();
    this.tail = this.tail.then(async () => {
      try {
        const next = apply(this.base);
        await save(next);
        this.base = next;
      } catch (e) {
        failed(e);
      } finally {
        this.pending.shift();
        this.render();
      }
    });
    return this.tail;
  }
}
const queues = new Map<string, unknown>();
export function change<T>(
  path: string,
  apply: (data: T) => T,
  save: (data: T) => Promise<unknown>,
  ...related: string[]
) {
  const key = [path];
  let queue = queues.get(path) as Edits<T> | undefined;
  if (!queue) {
    void queryClient.cancelQueries({ queryKey: key });
    queue = new Edits<T>(queryClient.getQueryData<T>(key)!, (data) => {
      if (queryClient.getQueryState(key)) queryClient.setQueryData(key, data);
    });
    queues.set(path, queue);
  }
  return queue.push(apply, save, report).then(() => {
    if (!queue.pending.length && queues.get(path) === queue) {
      queues.delete(path);
      return refresh(path, ...related);
    }
  });
}
