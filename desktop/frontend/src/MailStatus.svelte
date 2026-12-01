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

  let checking = $state(false);
  let result = $state("");
  let resultTimer;

  // Badge click: run the checker now instead of waiting for the 5-minute task.
  async function checkNow() {
    if (checking) return;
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

  let title = $derived.by(() => {
    if (!status) return "메일 확인 상태를 읽지 못했습니다";
    if (!status.registered) return "메일 확인이 등록되어 있지 않습니다 (작업 스케줄러 'aglink mail toast')";
    const head = status.lastRun ? `마지막 확인 ${clock(status.lastRun)}` : "아직 실행되지 않았습니다";
    const state =
      level === "stale" ? " · 15분 넘게 확인이 멈췄습니다" :
      level === "error" ? ` · 오류: ${status.error || "코드 " + status.lastResult}` : "";
    const recent = (status.recent || [])
      .map((m) => `• ${clock(Date.parse(m.at) / 1000)} ${m.from} — ${m.subject}`)
      .join("\n");
    if (status.checkError) return "확인 실패: " + status.checkError;
    return "클릭하면 지금 확인합니다\n" + head + state + (recent ? "\n\n최근 새 메일\n" + recent : "\n\n최근 새 메일 없음");
  });

  const dot = { ok: "bg-emerald-400", stale: "bg-amber-400", error: "bg-rose-400", off: "bg-slate-500" };
</script>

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
