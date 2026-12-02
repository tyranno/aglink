<script>
  import { onMount } from "svelte";
  import { ControlService } from "../bindings/github.com/tyranno/aglink-desktop";

  // The checker runs every 5 minutes; past 15 without a run it is stalled.
  const STALE_SECONDS = 15 * 60;
  const POLL_MS = 5 * 60 * 1000;

  let status = $state(null);
  let now = $state(Date.now());

  async function refresh() {
    try {
      status = JSON.parse(await ControlService.GetMailStatus());
    } catch {
      status = null;
    }
    now = Date.now();
  }

  let open = $state(false);
  let list = $state([]);
  let listError = $state("");
  let listLoading = $state(false);

  // The dropdown shows the latest inbox mails (read or not), not just new ones.
  async function loadList() {
    listLoading = true;
    listError = "";
    try {
      list = JSON.parse(await ControlService.ListRecentMail());
    } catch (e) {
      listError = "목록을 읽지 못했습니다";
    }
    listLoading = false;
  }
  let checking = $state(false);
  let result = $state("");
  let resultTimer;

  // Badge click: run the checker now instead of waiting for the 5-minute task.
  async function checkNow() {
    if (checking) return;
    open = true;
    void loadList();
    checking = true;
    result = "";
    try {
      status = JSON.parse(await ControlService.CheckMailNow());
      result = status.checkError ? "확인 실패" : status.newMail > 0 ? `새 메일 ${status.newMail}통` : "새 메일 없음";
    } catch {
      result = "확인 실패";
    }
    now = Date.now();
    checking = false;
    clearTimeout(resultTimer);
    resultTimer = setTimeout(() => (result = ""), 8000);
  }

  // Outlook is normally closed; clicking a listed mail starts it.
  async function openOutlook() {
    open = false;
    try {
      await ControlService.OpenOutlook();
    } catch {}
  }

  onMount(() => {
    void refresh();
    const t = setInterval(refresh, POLL_MS);
    return () => clearInterval(t);
  });

  // "ok" | "stale" | "error" | "off"
  let level = $derived.by(() => {
    if (!status || !status.registered) return "off";
    if (!status.ok || status.lastResult !== 0) return "error";
    if (!status.lastRun || now / 1000 - status.lastRun > STALE_SECONDS) return "stale";
    return "ok";
  });

  function clock(unix) {
    return new Date(unix * 1000).toLocaleTimeString("ko-KR", { hour: "2-digit", minute: "2-digit" });
  }

  // 메일 수신 시각: 오늘이 아니면 날짜(월/일)를 앞에 붙인다.
  function stamp(unix) {
    const d = new Date(unix * 1000);
    const t = clock(unix);
    if (d.toDateString() === new Date().toDateString()) return t;
    return `${d.getMonth() + 1}/${d.getDate()} ${t}`;
  }

  let title = $derived.by(() => {
    if (!status) return "메일 확인 상태를 읽지 못했습니다";
    if (!status.registered) return "메일 확인이 등록되어 있지 않습니다 (작업 스케줄러 'aglink mail toast')";
    const head = status.lastRun ? `마지막 확인 ${clock(status.lastRun)}` : "아직 실행되지 않았습니다";
    const state =
      level === "stale" ? " · 15분 넘게 확인이 멈췄습니다" :
      level === "error" ? ` · 오류: ${status.error || "코드 " + status.lastResult}` : "";
    const recent = (status.recent || [])
      .map((m) => `• ${stamp(Date.parse(m.at) / 1000)} ${m.from} — ${m.subject}`)
      .join("\n");
    if (status.checkError) return "확인 실패: " + status.checkError;
    return "클릭하면 지금 확인합니다\n" + head + state + (recent ? "\n\n최근 새 메일\n" + recent : "\n\n최근 새 메일 없음");
  });

  const dot = { ok: "bg-emerald-400", stale: "bg-amber-400", error: "bg-rose-400", off: "bg-slate-500" };
</script>

<svelte:window onclick={(e) => { if (open && !e.target.closest?.("[data-mailbox]")) open = false; }} />

<span class="relative inline-block" data-mailbox>
<button
  type="button"
  class="inline-flex shrink-0 cursor-pointer items-center gap-1.5 rounded-full bg-white/10 px-2 py-1 text-[11px] font-semibold text-slate-100 hover:bg-white/20 disabled:cursor-wait"
  {title}
  disabled={checking}
  onclick={checkNow}
>
  <span class={`h-1.5 w-1.5 rounded-full ${dot[level]}`}></span>
  {#if checking}📧 확인 중…{:else if result}📧 {result}{:else}📧{#if status?.lastRun && level !== "off"} {clock(status.lastRun)}{/if}{/if}
</button>
  {#if open}
    <div class="absolute right-0 top-full z-50 mt-1 w-80 rounded-lg border border-white/10 bg-slate-800 p-1 shadow-xl">
      {#if listLoading && !list.length}
        <div class="px-2 py-1.5 text-xs text-slate-400">불러오는 중…</div>
      {:else if listError && !list.length}
        <div class="px-2 py-1.5 text-xs text-rose-300">{listError}</div>
      {:else if list.length}
        {#each list as m (m.uid)}
          <button type="button" class="block w-full cursor-pointer rounded px-2 py-1.5 text-left hover:bg-white/10" onclick={openOutlook}>
            <div class="flex items-baseline justify-between gap-2 text-[11px] text-slate-400">
              <span class="truncate" class:font-semibold={!m.seen}>{m.from}</span><span class="shrink-0">{stamp(Date.parse(m.at) / 1000)}</span>
            </div>
            <div class="truncate text-xs text-slate-100" class:font-semibold={!m.seen}>{m.subject}</div>
          </button>
        {/each}
      {:else}
        <div class="px-2 py-1.5 text-xs text-slate-400">받은 메일이 없습니다</div>
      {/if}
      <button type="button" class="mt-1 block w-full cursor-pointer rounded px-2 py-1 text-left text-[11px] text-sky-300 hover:bg-white/10" onclick={openOutlook}>Outlook 열기</button>
    </div>
  {/if}
</span>
