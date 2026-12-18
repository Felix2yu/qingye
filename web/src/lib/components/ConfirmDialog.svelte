<script lang="ts">
  import { confirmState, answerConfirm } from '#lib/confirm.svelte.js';

  // 全站唯一确认框宿主，挂在 +layout.svelte。
  // 交互契约与 .github/web-presets/svelte ConfirmDialog 对齐：
  // Esc/遮罩/取消 = false、Tab 在两个按钮间循环、打开时锁滚动并记住归还焦点；
  // danger 初始焦点给「取消」，普通确认初始焦点给主按钮。
  let panel = $state<HTMLDivElement | undefined>(undefined);
  let okBtn = $state<HTMLButtonElement | undefined>(undefined);
  let cancelBtn = $state<HTMLButtonElement | undefined>(undefined);

  const FOCUSABLE =
    'button:not([disabled]),[href],input:not([disabled]),select:not([disabled]),textarea:not([disabled]),[tabindex]:not([tabindex="-1"])';

  function onKeydown(e: KeyboardEvent) {
    const pending = confirmState.current;
    if (!pending) return;
    if (e.key === 'Escape') {
      // 捕获阶段截断：页面/弹层上其它 Esc 逻辑必须让给确认框
      e.stopPropagation();
      answerConfirm(false);
      return;
    }
    if (e.key !== 'Tab' || !panel) return;
    const items = [...panel.querySelectorAll<HTMLElement>(FOCUSABLE)].filter(
      (el) => el.offsetParent !== null
    );
    if (items.length === 0) return;
    const first = items[0];
    const last = items[items.length - 1];
    const active = document.activeElement as HTMLElement | null;
    if (!panel.contains(active)) {
      e.preventDefault();
      (e.shiftKey ? last : first).focus();
      return;
    }
    if (e.shiftKey && active === first) {
      e.preventDefault();
      last.focus();
    } else if (!e.shiftKey && active === last) {
      e.preventDefault();
      first.focus();
    }
  }

  $effect(() => {
    const pending = confirmState.current;
    if (!pending) return;
    const opener = pending.opener;
    const prevOverflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    const raf = requestAnimationFrame(() => {
      (pending.danger ? cancelBtn : okBtn)?.focus();
    });
    window.addEventListener('keydown', onKeydown, true);
    return () => {
      cancelAnimationFrame(raf);
      window.removeEventListener('keydown', onKeydown, true);
      document.body.style.overflow = prevOverflow;
      // Svelte 会在状态刷新节拍内执行 cleanup；延迟到本次刷新结束后再判断单例是否已全部关闭。
      queueMicrotask(() => {
        if (
          !confirmState.current &&
          opener &&
          opener !== document.body &&
          document.contains(opener)
        ) {
          opener.focus();
        }
      });
    };
  });
</script>

{#if confirmState.current}
  <div class="cf-root">
    <button
      type="button"
      class="cf-veil"
      aria-label="关闭确认框"
      onclick={() => answerConfirm(false)}
    ></button>
    <div
      class="cf-panel"
      role="alertdialog"
      aria-modal="true"
      aria-label={confirmState.current.title}
      tabindex="-1"
      bind:this={panel}
    >
      <h2 class="cf-title">{confirmState.current.title}</h2>
      {#if confirmState.current.description}
        <p class="cf-desc">{confirmState.current.description}</p>
      {/if}
      <div class="cf-actions">
        <button
          type="button"
          class="cf-btn cf-cancel"
          bind:this={cancelBtn}
          onclick={() => answerConfirm(false)}
        >
          {confirmState.current.cancelText ?? '取消'}
        </button>
        <button
          type="button"
          class="cf-btn cf-ok"
          class:cf-danger={confirmState.current.danger}
          bind:this={okBtn}
          onclick={() => answerConfirm(true)}
        >
          {confirmState.current.confirmText ?? '确定'}
        </button>
      </div>
    </div>
  </div>
{/if}

<style>
  .cf-root {
    position: fixed;
    inset: 0;
    z-index: 1000;
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 16px;
  }
  .cf-veil {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    background: var(--overlay);
    padding: 0;
  }
  .cf-panel {
    position: relative;
    z-index: 1;
    width: min(420px, 100%);
    background: var(--surface);
    color: var(--text);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    box-shadow: var(--shadow-hover);
    padding: 22px 22px 18px;
    outline: none;
  }
  .cf-title {
    margin: 0 0 8px;
    font-size: 17px;
    font-weight: 700;
    line-height: 1.5;
  }
  .cf-desc {
    margin: 0;
    font-size: 14px;
    line-height: 1.7;
    color: var(--text-secondary);
    white-space: pre-line;
  }
  .cf-actions {
    margin-top: 20px;
    display: flex;
    justify-content: flex-end;
    gap: 10px;
  }
  .cf-btn {
    padding: 9px 18px;
    border-radius: var(--radius-sm);
    font-size: 14px;
    font-weight: 600;
    border: 1px solid transparent;
    transition:
      background 0.15s,
      border-color 0.15s,
      color 0.15s;
  }
  .cf-btn:focus-visible {
    outline: 2px solid var(--green-500);
    outline-offset: 2px;
  }
  .cf-cancel {
    background: var(--surface-2);
    color: var(--text);
    border-color: var(--border);
  }
  .cf-cancel:hover {
    border-color: var(--green-500);
  }
  .cf-ok {
    background: var(--green-600);
    color: var(--on-accent);
  }
  .cf-ok:hover {
    background: var(--primary-hover);
  }
  .cf-danger {
    background: var(--danger-strong);
    color: #fff;
  }
  .cf-danger:hover {
    background: var(--danger-strong);
    filter: brightness(0.94);
  }
  :global(:root[data-theme='dark']) .cf-danger {
    color: #2a1410;
  }
</style>
