import { writable } from 'svelte/store';
import { Events } from '@wailsio/runtime';
import { hasDesktopBridge } from '../backend';

export interface UpdateNotice {
  /** The newer release's version, or empty when none is known. */
  latest: string;
  /** True once GitHub has answered since the app started. */
  checked: boolean;
  /** True when the most recent attempt got no usable answer. */
  failed: boolean;
}

export const noUpdateNotice: UpdateNotice = Object.freeze({
  latest: '',
  checked: false,
  failed: false,
});

/** The one page the app opens for a new version. It is never taken from the network. */
export const releasePage = 'https://github.com/bigsk1/whatsup/releases/latest';

const version =
  /^(0|[1-9][0-9]{0,3})\.(0|[1-9][0-9]{0,3})\.(0|[1-9][0-9]{0,3})$/;

export function validateUpdateNotice(value: unknown): UpdateNotice {
  if (!value || typeof value !== 'object' || Array.isArray(value))
    throw new Error('Invalid update notice.');
  const record = value as Record<string, unknown>;
  if (
    Object.keys(record).length !== 3 ||
    typeof record.latest !== 'string' ||
    (record.latest !== '' && !version.test(record.latest)) ||
    typeof record.checked !== 'boolean' ||
    typeof record.failed !== 'boolean'
  )
    throw new Error('Invalid update notice.');
  return {
    latest: record.latest,
    checked: record.checked,
    failed: record.failed,
  };
}

type Subscribe = (callback: () => void) => () => void;

/**
 * Mirrors the desktop's opt-in update check. It only reads the last result:
 * the interface can neither start a check nor choose where one is sent.
 */
export function createUpdates(
  read = async (): Promise<unknown> => {
    if (!hasDesktopBridge()) return noUpdateNotice;
    return (
      await import('../../../bindings/whatsup/nativelifecycle')
    ).GetUpdateNotice();
  },
  subscribe: Subscribe = (callback) =>
    Events.On('whatsup:update-changed', () => callback()),
) {
  const state = writable<UpdateNotice>(noUpdateNotice);
  let generation = 0,
    mounted = false,
    enabled = false;
  async function refresh() {
    if (!mounted || !enabled) return;
    const epoch = ++generation;
    try {
      const notice = validateUpdateNotice(await read());
      if (mounted && enabled && epoch === generation) state.set(notice);
    } catch {
      // An unreadable or malformed result is shown as no result.
      if (mounted && enabled && epoch === generation) state.set(noUpdateNotice);
    }
  }
  return {
    state,
    refresh,
    /** Follows the saved choice. While it is off the desktop is not asked. */
    setEnabled(next: boolean) {
      if (next === enabled) return;
      enabled = next;
      generation++;
      if (enabled) void refresh();
      else state.set(noUpdateNotice);
    },
    mount() {
      mounted = true;
      // The event is only a prompt to read; its payload is not trusted.
      const stop = subscribe(() => void refresh());
      void refresh();
      return () => {
        mounted = false;
        generation++;
        stop();
        state.set(noUpdateNotice);
      };
    },
  };
}
