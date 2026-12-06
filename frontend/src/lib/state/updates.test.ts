import { get } from 'svelte/store';
import { describe, it, expect, vi } from 'vitest';
import {
  createUpdates,
  noUpdateNotice,
  releasePage,
  validateUpdateNotice,
} from './updates';

const available = { latest: '0.2.6', checked: true, failed: false };

describe('update notice', () => {
  it('accepts only a plain version number and two flags', () => {
    expect(validateUpdateNotice(available)).toEqual(available);
    expect(validateUpdateNotice({ ...noUpdateNotice })).toEqual(noUpdateNotice);
    for (const bad of [
      null,
      [],
      'text',
      { latest: '0.2.6', checked: true },
      { ...available, url: 'https://example.invalid/download.exe' },
      { ...available, latest: 'v0.2.6' },
      { ...available, latest: '0.2' },
      { ...available, latest: '0.2.6-rc1' },
      { ...available, latest: '0.02.6' },
      { ...available, latest: '<b>0.2.6</b>' },
      { ...available, latest: 'https://example.invalid' },
      { ...available, latest: 26 },
      { ...available, checked: 'true' },
      { ...available, failed: 0 },
    ])
      expect(() => validateUpdateNotice(bad)).toThrow();
  });

  it('opens a fixed GitHub page, never an address from the desktop', () => {
    expect(releasePage).toBe(
      'https://github.com/bigsk1/whatsup/releases/latest',
    );
  });

  it('asks the desktop nothing until the choice is on, then reads after each change event', async () => {
    let current: unknown = noUpdateNotice;
    const read = vi.fn(async () => current);
    let emit!: () => void;
    const store = createUpdates(read, (callback) => {
      emit = callback;
      return () => {};
    });
    store.setEnabled(true);
    await store.refresh();
    expect(read).not.toHaveBeenCalled();
    store.setEnabled(false);
    const stop = store.mount();
    emit();
    await store.refresh();
    expect(read).not.toHaveBeenCalled();

    store.setEnabled(true);
    await vi.waitFor(() => expect(read).toHaveBeenCalledTimes(1));
    expect(get(store.state)).toEqual(noUpdateNotice);
    current = available;
    emit();
    await vi.waitFor(() => expect(get(store.state)).toEqual(available));

    // Switching it off hides the notice at once and stops the reads.
    store.setEnabled(false);
    expect(get(store.state)).toEqual(noUpdateNotice);
    emit();
    await Promise.resolve();
    expect(read).toHaveBeenCalledTimes(2);

    store.setEnabled(true);
    await vi.waitFor(() => expect(get(store.state)).toEqual(available));
    stop();
    expect(get(store.state)).toEqual(noUpdateNotice);
    emit();
    await Promise.resolve();
    expect(read).toHaveBeenCalledTimes(3);
  });

  it('shows no result for a malformed or failed read, and drops a late one', async () => {
    let current: unknown = available;
    let fail = false;
    const store = createUpdates(
      async () => {
        if (fail) throw new Error('synthetic bridge failure');
        return current;
      },
      () => () => {},
    );
    const stop = store.mount();
    store.setEnabled(true);
    await vi.waitFor(() => expect(get(store.state)).toEqual(available));
    current = { ...available, latest: 'javascript:alert(1)' };
    await store.refresh();
    expect(get(store.state)).toEqual(noUpdateNotice);
    current = available;
    await store.refresh();
    expect(get(store.state)).toEqual(available);
    fail = true;
    await store.refresh();
    expect(get(store.state)).toEqual(noUpdateNotice);
    stop();

    for (const leave of ['unmount', 'switch off'] as const) {
      let release!: (value: unknown) => void;
      const slow = createUpdates(
        () => new Promise((resolve) => (release = resolve)),
        () => () => {},
      );
      const stopSlow = slow.mount();
      slow.setEnabled(true);
      await vi.waitFor(() => expect(release).toBeTypeOf('function'));
      if (leave === 'unmount') stopSlow();
      else slow.setEnabled(false);
      release(available);
      await Promise.resolve();
      await Promise.resolve();
      expect(get(slow.state)).toEqual(noUpdateNotice);
      stopSlow();
    }
  });
});
