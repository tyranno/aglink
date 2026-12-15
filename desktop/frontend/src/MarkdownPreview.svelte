<script>
  import { renderMarkdown } from "./markdown.js";
  import { ControlService } from "../bindings/github.com/tyranno/aglink-desktop";

  let {
    open = false,
    name = "",
    path = "",
    content = "",
    error = "",
    isMarkdown = false,
    onClose = () => {},
  } = $props();

  let body = $state(null);
  const isHtml = $derived(/\.(html?|xhtml)$/i.test(path || name));

  // Panel width, dragged from the left edge and remembered across launches.
  const WIDTH_KEY = "aglink.previewWidth";
  const MIN_WIDTH = 320;
  function clampWidth(w) {
    return Math.max(MIN_WIDTH, Math.min(w, Math.floor(window.innerWidth * 0.95)));
  }
  let width = $state(clampWidth(Number(localStorage.getItem(WIDTH_KEY)) || 560));
  let dragging = $state(false);

  function startResize(e) {
    e.preventDefault();
    dragging = true;
    const move = (ev) => { width = clampWidth(window.innerWidth - ev.clientX); };
    const up = () => {
      dragging = false;
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", up);
      localStorage.setItem(WIDTH_KEY, String(width));
    };
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", up);
  }

  let htmlFrame = $state(null);

  // Print the rendered view (not the source). HTML files print their own frame;
  // markdown/text print the already-rendered DOM through a throwaway frame with
  // scripts disabled (same-origin only so the parent can call print()).
  function printPreview() {
    if (isHtml) {
      htmlFrame?.contentWindow?.print();
      return;
    }
    if (!body) return;
    const f = document.createElement("iframe");
    f.setAttribute("sandbox", "allow-same-origin allow-modals");
    f.style.cssText = "position:fixed;right:0;bottom:0;width:0;height:0;border:0";
    const css = `body{font:13px/1.6 "Malgun Gothic",sans-serif;color:#000;margin:16px}
      pre,code{font-family:Consolas,"D2Coding",monospace;white-space:pre-wrap;word-break:break-word}
      pre{background:#f4f4f4;padding:8px;border-radius:4px}
      table{border-collapse:collapse}td,th{border:1px solid #999;padding:4px 8px}
      img{max-width:100%}`;
    f.srcdoc = `<!doctype html><meta charset="utf-8"><title>${name.replace(/[<&]/g, "")}</title><style>${css}</style><body>${body.innerHTML}</body>`;
    f.onload = () => {
      f.contentWindow.focus();
      f.contentWindow.print();
      setTimeout(() => f.remove(), 60000);
    };
    document.body.appendChild(f);
  }

  // Re-render the content into a DOM node whenever the shown file changes. Only
  // ever uses renderMarkdown (textContent-only) or a textContent <pre>, so a
  // file that contains HTML/script can never inject into the page.
  $effect(() => {
    if (!body || isHtml) return;
    void open;
    void content;
    void isMarkdown;
    void error;
    body.replaceChildren();
    if (error) return;
    if (isMarkdown) {
      body.appendChild(renderMarkdown(content, document));
    } else {
      const pre = document.createElement("pre");
      pre.className = "preview-pre";
      pre.textContent = content;
      body.appendChild(pre);
    }
  });
</script>

{#if open}
  <!-- svelte-ignore a11y_click_events_have_key_events a11y_no_static_element_interactions -->
  <div class="fixed inset-0 z-40 bg-black/25" onclick={onClose}></div>
  <aside
    class="fixed right-0 top-0 bottom-0 z-50 flex max-w-[95vw] flex-col border-l border-slate-200 bg-white text-slate-900 shadow-2xl dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100"
    class:select-none={dragging}
    style="width: {width}px"
  >
    <!-- svelte-ignore a11y_no_static_element_interactions -->
    <div
      class="absolute -left-1 top-0 bottom-0 z-10 w-2 cursor-col-resize hover:bg-sky-400/40"
      class:bg-sky-400={dragging}
      onpointerdown={startResize}
      ondblclick={() => { width = clampWidth(560); localStorage.setItem(WIDTH_KEY, "560"); }}
      title="드래그해서 폭 조절 (더블클릭: 기본 폭)"
    ></div>
    <header class="flex flex-shrink-0 items-center gap-2 border-b border-slate-200 px-3 py-2 dark:border-slate-700">
      <span class="text-xs font-semibold uppercase tracking-wide text-slate-400 dark:text-slate-500">미리보기</span>
      <span class="min-w-0 flex-1 truncate text-sm font-semibold" title={path || name}>{name || "미리보기"}</span>
      {#if !error}
        <button
          class="rounded-md px-2 py-1 text-sm text-slate-500 hover:bg-slate-100 hover:text-slate-800 dark:text-slate-400 dark:hover:bg-slate-700 dark:hover:text-slate-100"
          onclick={printPreview}
          title="렌더링된 내용 인쇄"
          aria-label="인쇄"
        >🖨</button>
      {/if}
      {#if path}
        <button
          class="rounded-md px-2 py-1 text-sm text-slate-500 hover:bg-slate-100 hover:text-slate-800 dark:text-slate-400 dark:hover:bg-slate-700 dark:hover:text-slate-100"
          onclick={() => ControlService.RevealInFolder(path).catch(() => {})}
          title="탐색기에서 파일 위치 열기"
          aria-label="폴더 열기"
        >📂</button>
      {/if}
      <button
        class="rounded-md px-2 py-1 text-sm text-slate-500 hover:bg-slate-100 hover:text-slate-800 dark:text-slate-400 dark:hover:bg-slate-700 dark:hover:text-slate-100"
        onclick={onClose}
        title="닫기 (Esc)"
        aria-label="닫기"
      >✕</button>
    </header>
    {#if error}
      <div class="px-4 py-4 text-sm text-rose-600 dark:text-rose-300">{error}</div>
    {:else if isHtml}
      <!-- Rendered in a fully sandboxed frame (no scripts, no same-origin), so the
           file shows as a page but cannot run code or reach the app. -->
      <iframe bind:this={htmlFrame} class="min-h-0 w-full flex-1 border-0 bg-white" sandbox="allow-same-origin allow-modals" srcdoc={content} title={name || "미리보기"}></iframe>
    {:else}
      <div class="markdown-body flex-1 overflow-auto px-4 py-3 text-[13px] leading-5" bind:this={body}></div>
    {/if}
  </aside>
{/if}

<style>
  /* Global: the <pre> is created in the $effect above, so it never gets this
     component's scope class. It must also beat ".markdown-body pre" (the dark
     code-block box from PaneNode), which otherwise paints the panel's dark text
     on a #1e1e1e background in light mode and turns off wrapping. */
  :global(.markdown-body pre.preview-pre) {
    white-space: pre-wrap;
    word-break: break-word;
    font-family: ui-monospace, "D2Coding", Consolas, monospace;
    font-size: 12px;
    margin: 0;
    padding: 0;
    border-radius: 0;
    background: transparent;
    color: inherit;
    overflow-x: visible;
  }

  /* File paths inside chat messages that open this panel. Defined global so the
     spans markdown.js injects into message bubbles (class "md-file-link") pick
     it up wherever they render. */
  :global(.md-file-link) {
    color: #2563eb;
    text-decoration: underline;
    text-decoration-style: dotted;
    text-underline-offset: 2px;
    cursor: pointer;
    font-family: ui-monospace, "D2Coding", Consolas, monospace;
    word-break: break-all;
  }
  :global(.md-file-link:hover) {
    text-decoration-style: solid;
  }
  :global(.dark .md-file-link) {
    color: #7dd3fc;
  }
</style>
