export function el<T extends HTMLElement>(selector: string): T {
  const found = document.querySelector<T>(selector);
  if (!found) throw new Error(`${selector} がありません`);
  return found;
}

export const all = <T extends HTMLElement>(selector: string): T[] =>
  [...document.querySelectorAll<T>(selector)];

/** 文字は必ずtextContentで入れ、ファイル名などをHTMLとして解釈させない。 */
export function make<K extends keyof HTMLElementTagNameMap>(
  tag: K, text = "", className = "",
): HTMLElementTagNameMap[K] {
  const node = document.createElement(tag);
  node.textContent = text;
  if (className) node.className = className;
  return node;
}

let busy = false;

/** 通信中は操作を止め、失敗は画面に表示する。成功したらtrueを返す。 */
export async function run(progress: string, action: () => Promise<string>): Promise<boolean> {
  if (busy) return false;
  busy = true;
  const message = el("#message");
  document.body.inert = true;
  message.className = "";
  message.textContent = progress;
  try {
    message.textContent = await action();
    return true;
  } catch (error) {
    message.className = "error";
    message.textContent = error instanceof Error ? error.message : "処理に失敗しました。";
    return false;
  } finally {
    document.body.inert = false;
    busy = false;
  }
}
