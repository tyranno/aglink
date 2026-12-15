<script>
  // New-mail popup, bottom-right above the tray. Go sends the text on
  // "mail:show"; it fades out by itself unless the mouse is over it, and a
  // click opens Outlook ("mail:open").
  import { Events } from "@wailsio/runtime";

  const FADE_MS = 300;
  const LINGER_MS = 12000;

  let title = $state("");
  let lines = $state([]);
  let fading = $state(false);
  let hovered = false;
  let timer = null;

  function arm() {
    clearTimeout(timer);
    fading = false;
    if (!hovered) timer = setTimeout(fadeOut, LINGER_MS);
  }

  function fadeOut() {
    clearTimeout(timer);
    fading = true;
    timer = setTimeout(() => {
      Events.Emit("mail:hide");
      fading = false;
    }, FADE_MS);
  }

  Events.On("mail:show", (event) => {
    title = event.data?.title || "";
    lines = event.data?.lines || [];
    arm();
  });
</script>

<!-- svelte-ignore a11y_click_events_have_key_events a11y_no_static_element_interactions -->
<div
  class="toast"
  class:fading
  role="button"
  tabindex="-1"
  onclick={() => Events.Emit("mail:open")}
  onmouseenter={() => {
    hovered = true;
    clearTimeout(timer);
    fading = false;
  }}
  onmouseleave={() => {
    hovered = false;
    arm();
  }}
>
  <div class="head">
    <span>✉ {title}</span>
    <button
      onclick={(e) => {
        e.stopPropagation();
        fadeOut();
      }}
      title="닫기">✕</button>
  </div>
  <div class="body">
    {#each lines as l}
      <div class="line">{l}</div>
    {/each}
  </div>
</div>

<style>
  :global(html),
  :global(body) {
    margin: 0;
    height: 100%;
    overflow: hidden;
    background: #fffbeb;
  }
  .toast {
    display: flex;
    flex-direction: column;
    height: 100vh;
    box-sizing: border-box;
    border: 1px solid #f59e0b;
    color: #1f2937;
    font: 14px/1.3 "Segoe UI", "Malgun Gothic", sans-serif;
    cursor: pointer;
    animation: fadein 0.25s ease-out;
    transition: opacity 0.3s;
  }
  .toast.fading {
    opacity: 0;
  }
  .head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex: none;
    height: 34px;
    padding: 0 4px 0 14px;
    font-weight: 600;
    color: #b45309;
    border-bottom: 1px solid #fde68a;
    user-select: none;
  }
  .head button {
    width: 34px;
    height: 34px;
    background: none;
    border: 0;
    color: #6b7280;
    font: inherit;
    cursor: pointer;
  }
  .head button:hover {
    color: #111827;
  }
  .body {
    flex: 1;
    min-height: 0;
    overflow: hidden;
    padding: 10px 14px;
  }
  .line {
    margin-bottom: 6px;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  @keyframes fadein {
    from { opacity: 0; transform: translateY(8px); }
  }
</style>
