import { channelIndex, channelLabel, isPermanentChannel, permanentDestination } from './channels.ts';
import { restoreDialogFocus } from './focus.ts';
import type { Channel, ChannelRedirects } from './types.ts';

export type ShelfSendDestinationState = {
  destination: string;
  trackedId: string;
  trackedLabel: string;
  missingMessage: string;
};

export type ShelfSendReconcileResult = {
  state: ShelfSendDestinationState;
  changed: boolean;
  clearedError: boolean;
};

export type ShelfSendFocusTarget =
  | { kind: 'destination'; id: string }
  | { kind: 'search' }
  | { kind: 'note' }
  | { kind: 'select' }
  | { kind: 'save' }
  | { kind: 'dialog' };

export interface ShelfSendControls {
  dialog?: HTMLDialogElement | null;
  panel?: HTMLElement | null;
  search?: HTMLElement | null;
  note?: HTMLElement | null;
  select?: HTMLElement | null;
  save?: HTMLElement | null;
  close?: HTMLElement | null;
  findDestination?: (id: string) => HTMLElement | null | undefined;
}

export function initialShelfDestinationState(
  channels: Channel[],
  current?: Channel
): ShelfSendDestinationState {
  const initial = current && isPermanentChannel(current) ? current : permanentDestination(channels);
  if (!initial) {
    return { destination: '', trackedId: '', trackedLabel: '', missingMessage: '' };
  }
  return {
    destination: initial.id,
    trackedId: initial.id,
    trackedLabel: channelLabel(initial),
    missingMessage: ''
  };
}

export function selectShelfDestination(
  channels: Channel[],
  nextId: string
): ShelfSendDestinationState {
  const chosen = channels.find((ch) => ch.id === nextId && isPermanentChannel(ch));
  if (!chosen) {
    return { destination: '', trackedId: '', trackedLabel: '', missingMessage: '' };
  }
  return {
    destination: chosen.id,
    trackedId: chosen.id,
    trackedLabel: channelLabel(chosen),
    missingMessage: ''
  };
}

export function reconcileShelfDestination(
  state: ShelfSendDestinationState,
  channels: Channel[],
  channelRedirects?: ChannelRedirects
): ShelfSendReconcileResult {
  if (!state.destination) {
    return { state, changed: false, clearedError: false };
  }

  const direct = channels.find((ch) => ch.id === state.destination);
  if (direct) {
    const label = channelLabel(direct);
    if (isPermanentChannel(direct)) {
      if (state.trackedId === direct.id && state.trackedLabel === label && !state.missingMessage) {
        return { state, changed: false, clearedError: false };
      }
      return {
        state: {
          destination: direct.id,
          trackedId: direct.id,
          trackedLabel: label,
          missingMessage: ''
        },
        changed: true,
        clearedError: false
      };
    }
    const display = label || state.trackedLabel;
    return {
      state: {
        destination: '',
        trackedId: direct.id,
        trackedLabel: display,
        missingMessage: display
          ? `${display} now expires automatically. Choose another channel to save.`
          : 'The selected channel now expires automatically. Choose another channel to save.'
      },
      changed: true,
      clearedError: true
    };
  }

  const remapped = channelIndex(channels, [], channelRedirects).resolve(state.destination);
  if (remapped) {
    const targetLabel = channelLabel(remapped);
    if (isPermanentChannel(remapped)) {
      return {
        state: {
          destination: remapped.id,
          trackedId: remapped.id,
          trackedLabel: targetLabel,
          missingMessage: ''
        },
        changed: true,
        clearedError: true
      };
    }
    const sourceLabel = state.trackedLabel;
    return {
      state: {
        destination: '',
        trackedId: state.trackedId || state.destination,
        trackedLabel: sourceLabel || targetLabel,
        missingMessage: sourceLabel
          ? `${sourceLabel} was merged into ${targetLabel}, which expires automatically. Choose another channel to save.`
          : `${targetLabel} expires automatically. Choose another channel to save.`
      },
      changed: true,
      clearedError: true
    };
  }

  const deletedLabel = state.trackedLabel;
  return {
    state: {
      destination: '',
      trackedId: state.trackedId || state.destination,
      trackedLabel: deletedLabel,
      missingMessage: deletedLabel
        ? `${deletedLabel} was deleted. Choose another channel to save.`
        : 'The selected channel was deleted. Choose another channel to save.'
    },
    changed: true,
    clearedError: true
  };
}

export function captureShelfSendFocusTarget(
  activeElement: Element | null | undefined,
  controls: ShelfSendControls,
  fallbackDestinationId?: string
): ShelfSendFocusTarget {
  if (activeElement && controls.panel?.contains(activeElement)) {
    if (activeElement === controls.search) return { kind: 'search' };
    if (activeElement === controls.note) return { kind: 'note' };
    if (activeElement === controls.select) return { kind: 'select' };
    if (activeElement === controls.save) return { kind: 'save' };
    const dest = activeElement.closest?.('[data-target-id]') as HTMLElement | null | undefined;
    const id = dest && controls.panel.contains(dest) ? dest.dataset?.targetId : undefined;
    if (id) return { kind: 'destination', id };
  }
  if (fallbackDestinationId) return { kind: 'destination', id: fallbackDestinationId };
  return { kind: 'save' };
}

export function resolveShelfSendFocusCandidates(
  target: ShelfSendFocusTarget,
  controls: ShelfSendControls,
  remappedDestinationId?: string
): Array<HTMLElement | null | undefined> {
  switch (target.kind) {
    case 'destination': {
      const exact = controls.findDestination?.(target.id);
      const remapped =
        remappedDestinationId && remappedDestinationId !== target.id
          ? controls.findDestination?.(remappedDestinationId)
          : null;
      return [exact, remapped, controls.search, controls.note, controls.select, controls.close];
    }
    case 'save':
      return [controls.save, controls.select, controls.note, controls.search, controls.close];
    case 'note':
      return [controls.note, controls.save, controls.select, controls.search, controls.close];
    case 'select':
      return [controls.select, controls.note, controls.save, controls.search, controls.close];
    case 'search':
      return [controls.search, controls.note, controls.save, controls.close];
    case 'dialog':
      return [controls.search, controls.note, controls.select, controls.save, controls.close];
  }
}

export function restoreShelfSendFocus(
  target: ShelfSendFocusTarget,
  controls: ShelfSendControls,
  activeElement: Element | null | undefined,
  remappedDestinationId?: string
): HTMLElement | null {
  const dialog = controls.dialog;
  if (!dialog?.isConnected || !dialog.open) return null;
  const body = dialog.ownerDocument?.body ?? (typeof document !== 'undefined' ? document.body : null);
  if (activeElement && activeElement !== body && activeElement !== dialog && dialog.contains(activeElement)) {
    return null;
  }
  const focused = restoreDialogFocus(
    dialog,
    resolveShelfSendFocusCandidates(target, controls, remappedDestinationId)
  );
  if (focused && focused !== dialog) {
    focused.scrollIntoView?.({ block: 'nearest', inline: 'nearest' });
  }
  return focused;
}
