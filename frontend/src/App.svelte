<script lang="ts">
  import { onDestroy, onMount, tick, untrack } from 'svelte';
  import { Browser } from '@wailsio/runtime';
  import { copyText } from './lib/clipboard';
  import Icon from './lib/icons/Icon.svelte';
  import Logo from './lib/brand/Logo.svelte';
  import Avatar from './lib/components/Avatar.svelte';
  import EmojiPicker from './lib/components/EmojiPicker.svelte';
  import { presenceTone, type Tone } from './lib/presence';
  import SettingsDialog from './lib/components/SettingsDialog.svelte';
  import PairingDialog from './lib/components/PairingDialog.svelte';
  import InvitationDialog from './lib/components/InvitationDialog.svelte';
  import ForgetContactDialog from './lib/components/ForgetContactDialog.svelte';
  import HistoryDialog from './lib/components/HistoryDialog.svelte';
  import ImageViewer from './lib/components/ImageViewer.svelte';
  import DeleteAttachmentDialog from './lib/components/DeleteAttachmentDialog.svelte';
  import InlineAttachment from './lib/components/InlineAttachment.svelte';
  import { conversationTimeline } from './lib/state/timeline';
  import { createNotificationActivation } from './lib/state/notification-activation';
  import { createUpdates, releasePage } from './lib/state/updates';
  import { createHistoryActions } from './lib/state/history';
  import {
    createAppPreferences,
    type AppPreferences,
  } from './lib/state/preferences';
  import { createSession } from './lib/state/session';
  import ContactList from './lib/components/ContactList.svelte';
  import AttachmentPanel from './lib/components/AttachmentPanel.svelte';
  import PassphraseDialog from './lib/components/PassphraseDialog.svelte';
  import RecoveryDialog from './lib/components/RecoveryDialog.svelte';
  import { createSecurity, type SecurityOperation } from './lib/state/security';
  import { createAttachments } from './lib/state/attachments';
  import { createRelayChange } from './lib/state/relay';
  import RelayApprovalDialog from './lib/components/RelayApprovalDialog.svelte';
  import CallButton from './lib/components/CallButton.svelte';
  import CallOverlay from './lib/components/CallOverlay.svelte';
  import CallConfirmDialog from './lib/components/CallConfirmDialog.svelte';
  import { createCalls } from './lib/state/calls';
  import { primeAudio } from './lib/call/context';
  import {
    createContacts,
    selectedConversation,
    contactLabel,
    connectionLabel as describeConnection,
  } from './lib/state/contacts';
  import { type Status, type StatusMethod } from './lib/backend';
  import { hasPairingIdentity } from './lib/pairing';
  import { createPairing } from './lib/state/pairing';
  import { validMessageText, type ConversationSnapshot } from './lib/messaging';
  import {
    applyPreferences,
    readPreferences,
    savePreferences,
    type Preferences,
  } from './lib/themes/preferences';
  import { createProfile } from './lib/state/profile';
  import { createContactStorage } from './lib/state/storage';
  import { createFileDrag } from './lib/state/file-drag';
  import { createAvatars } from './lib/state/avatars';
  import type { LocalProfile } from './lib/profile';

  // Switching voice calls off releases the microphone in this window at once,
  // before the desktop is asked and whatever it answers.
  const appPreferences = createAppPreferences(undefined, (next) => {
    // Switching video off ends a video call, so its capture stops here too.
    if (
      !next.voiceCalls ||
      (!next.videoCalls && $callsState.current?.video) ||
      next.directTrafficOnly !== $appPreferencesState.value.directTrafficOnly
    )
      calls.stopCapture();
  });
  const appPreferencesState = appPreferences.state;
  // Calls need unlocked storage but must not wait for unrelated busy work:
  // hanging up always has to go through.
  const calls = createCalls({
    enabled: () => mounted && native && status.storageState === 'unlocked',
    ringMuted: () => $appPreferencesState.value.callRingMuted,
    // Video is not sent over a relay until the person chooses to.
    relayed: (contactID) =>
      $contactsState.contacts.find((contact) => contact.contactID === contactID)
        ?.path === 'Relayed',
  });
  const callsState = calls.state;
  let callConfirm: CallConfirmDialog;
  const session = createSession();
  const sessionState = session.state;
  const security = createSecurity({
    changed: applySecurityStatus,
    failed: () => void tick().then(() => refresh()),
    beforeImport: () => {
      clearPairing();
      clearConversation();
      clearProfile();
    },
  });
  const securityState = security.state;
  const status = $derived($sessionState.status);
  let preferences = $state(readPreferences());
  const native = $derived($sessionState.native);
  let changingDirectTraffic = $state(false);
  const busy = $derived(
    changingDirectTraffic ||
      $sessionState.busy ||
      $securityState.busy ||
      $securityState.summary.busy,
  );
  let notice = $state('');
  let search = $state('');
  let settings: SettingsDialog;
  let settingsOpen = $state(false);
  const profiles = createProfile({
    enabled: conversationEnabled,
    selectedContact: () => conversation.contactID,
    apply: (value) => contacts.apply(value),
  });
  const profileState = profiles.state;
  const avatars = createAvatars();
  const avatarState = avatars.state;
  const contactPhotos = $derived(
    Object.fromEntries(
      $avatarState.snapshot?.showContactPhotos
        ? $avatarState.snapshot.contacts.map((contact) => [
            contact.contactID,
            contact.url,
          ])
        : [],
    ),
  );
  const profile = $derived($profileState.profile);
  const profileLoading = $derived($profileState.loading);
  const profileSaving = $derived($profileState.saving);
  const profileNotice = $derived($profileState.notice);
  const contactSaving = $derived($profileState.contactSaving);
  const contactNotice = $derived($profileState.contactNotice);
  let aboutDialog: HTMLDialogElement;
  let invitationDialog: InvitationDialog;
  let forgetDialog: ForgetContactDialog;
  let historyDialog: HistoryDialog;
  const historyActions = createHistoryActions();
  const historyState = historyActions.state;
  let mounted = false;
  const pairings = createPairing({
    enabled: conversationEnabled,
    available: () => status.pairingAvailable,
    contactCount: () => $contactsState.contacts.length,
    changed: () => void contacts.reload(),
  });
  const pairingState = pairings.state;
  const pairing = $derived($pairingState.pairing);
  const pairingNotice = $derived($pairingState.pairingNotice);
  const actionRequest = $derived($pairingState.actionRequest);
  const actionKind = $derived($pairingState.actionKind);
  const invitationBusy = $derived($pairingState.invitationBusy);
  const contacts = createContacts();
  const attachments = createAttachments();
  const attachmentsState = attachments.state;
  const contactStorage = createContactStorage();
  const contactStorageState = contactStorage.state;
  const fileDrag = createFileDrag();
  const fileDragState = fileDrag.state;
  const relayChange = createRelayChange();
  const relayState = relayChange.state;
  const relayActions = {
    draft: (value: string) => relayChange.setDraft(value),
    consent: (value: boolean) => relayChange.setConsent(value),
    preset: () => relayChange.preset(),
    propose: () => void relayChange.propose(),
    cancel: (id: string) => void relayChange.cancel(id),
    reload: () => void relayChange.reload(),
    manual: (value: boolean) => relayChange.setManual(value),
    export: () => void relayChange.exportCarry(),
    copy: () => void relayChange.copyCarry(),
    importText: (value: string) => relayChange.setImportText(value),
    inspect: () => void relayChange.inspectCarry(),
  };
  const contactsState = contacts.state;
  $effect(() =>
    avatars.scope(
      mounted && native && !busy && status.storageState === 'unlocked',
      $contactsState.contacts.map((contact) => contact.contactID),
    ),
  );
  const conversation = $derived(selectedConversation($contactsState));
  const attachmentsSelected = $derived(
    $attachmentsState.contactID === conversation.contactID,
  );
  const timeline = $derived(
    conversationTimeline(
      conversation.messages,
      attachmentsSelected && status.attachmentsAvailable
        ? $attachmentsState.items
        : [],
    ),
  );
  const activation = createNotificationActivation((id) => {
    settings.close();
    search = '';
    selectConversation(id);
  });
  const activationState = activation.state;
  const updates = createUpdates();
  const updatesState = updates.state;
  // The desktop is asked for a result only while the saved choice is on.
  $effect(() => {
    updates.setEnabled(
      native &&
        $appPreferencesState.loaded &&
        $appPreferencesState.value.updateCheck,
    );
  });
  $effect(() => {
    $activationState;
    activation.resolve(
      conversationEnabled(),
      $contactsState.loaded,
      $contactsState.contacts.map((contact) => contact.contactID),
    );
  });
  const conversationNotice = $derived(
    $contactsState.notices[conversation.contactID] || $contactsState.notice,
  );
  const draft = $derived($contactsState.drafts[conversation.contactID] ?? '');
  const sending = $derived(
    Boolean($contactsState.sending[conversation.contactID]),
  );
  const connecting = $derived(
    Boolean($contactsState.connecting[conversation.contactID]),
  );
  const pausing = $derived(
    Boolean($contactsState.pausing[conversation.contactID]),
  );
  const messageInputAllowed = $derived(
    conversation.canSend && !conversation.paused && !pausing,
  );
  const forgetting = $derived(
    Object.values($contactsState.forgetting).some(Boolean),
  );
  let conversationEpoch = 0;
  const attachmentWireAllowed = $derived(
    !conversation.paused &&
      !pausing &&
      conversation.state !== 'peer-removed' &&
      !(conversation.state === 'connected' && conversation.peerProtocol === 3),
  );
  const attachmentStageAllowed = $derived(
    conversation.state !== 'peer-removed' && !conversation.paused && !pausing,
  );
  let dragInputEligible = false;
  $effect(() => {
    const allowed =
      native &&
      status.storageState === 'unlocked' &&
      status.attachmentsAvailable &&
      attachmentStageAllowed &&
      attachmentsSelected &&
      $attachmentsState.inputReady &&
      $sessionState.windowVisible &&
      !settingsOpen &&
      !$attachmentsState.deleteTarget &&
      !busy;
    fileDrag.select(conversation.contactID, allowed);
    if (allowed && !dragInputEligible) void fileDrag.ready();
    dragInputEligible = allowed;
  });
  $effect(() => {
    attachments.setConnection(
      pausing ? 'paused' : conversation.state,
      conversation.peerProtocol,
    );
    if (
      native &&
      status.storageState === 'unlocked' &&
      conversation.contactID &&
      conversation.state !== 'peer-removed' &&
      !conversation.paused &&
      !pausing
    ) {
      relayChange.start();
      relayChange.select(conversation.contactID, {
        peerProtocol: conversation.peerProtocol,
        attachmentsSupported: conversation.attachmentsSupported,
        contactControlsSupported: conversation.contactControlsSupported,
      });
    } else relayChange.stop();
  });

  $effect(() => {
    if (
      native &&
      status.storageState === 'unlocked' &&
      status.attachmentsAvailable
    ) {
      attachments.start();
      void attachments.select(conversation.contactID);
    } else {
      attachments.stop();
    }
  });

  function clearConversation() {
    // Storage locked or changed: release the ring and the microphone first.
    calls.reset();
    fileDrag.select('', false);
    contactStorage.stop();
    relayChange.stop();
    attachments.stop();
    historyActions.reset();
    historyDialog?.close();
    conversationEpoch += 1;
    contacts.stop();
    search = '';
    profiles.resetContact();
  }

  const clearProfile = () => {
    profiles.stop();
    avatars.stop();
  };
  const refreshLocalProfile = () => profiles.refresh();
  const updateProfile = (value: LocalProfile) => profiles.save(value);
  const updateContactName = (id: string, name: string) =>
    profiles.saveName(id, name);

  function settingsChanged(open: boolean) {
    settingsOpen = open;
    contacts.setVisible(
      $sessionState.windowVisible && !document.hidden && !open,
    );
    if (open) {
      void refreshLocalProfile();
      void avatars.reload();
      if (native) void appPreferences.load();
      if (native) void security.load();
      if (native && conversation.contactID) void relayChange.reload();
    }
  }

  function openSettings() {
    attachments.closeImage();
    if (forgetDialog?.isOpen() || historyDialog?.isOpen()) return;
    if (aboutDialog?.open) aboutDialog.close();
    settings.show();
  }

  async function saveAppPreferences(value: AppPreferences) {
    if (
      value.directTrafficOnly === $appPreferencesState.value.directTrafficOnly
    ) {
      await appPreferences.save(value);
      return;
    }
    if (busy || $appPreferencesState.busy || !status.directOnlyAvailable)
      return;
    changingDirectTraffic = true;
    try {
      await appPreferences.save(value);
    } finally {
      changingDirectTraffic = false;
      // The desktop can have retired the connection even if a later step failed.
      if (mounted) await refresh('GetStatus', { reloadPreferences: false });
    }
  }

  function conversationEnabled() {
    return mounted && native && !busy && status.storageState === 'unlocked';
  }

  function acceptConversation(
    value: ConversationSnapshot,
    epoch: number,
    selectedContact?: string,
  ): boolean {
    if (
      epoch !== conversationEpoch ||
      !conversationEnabled() ||
      (selectedContact !== undefined &&
        (selectedContact !== conversation.contactID ||
          value.contactID !== selectedContact))
    )
      return false;
    return contacts.apply(value);
  }

  function startConversationEvents() {
    if (conversationEnabled()) void contacts.start();
  }

  async function connectConversation() {
    if (conversationEnabled()) await contacts.connect();
  }

  async function queueMessage() {
    if (!conversationEnabled()) return;
    const contactID = conversation.contactID;
    const epoch = conversationEpoch;
    if (
      (await contacts.send()) &&
      epoch === conversationEpoch &&
      contactID === conversation.contactID
    )
      await revealLatestMessages();
  }

  function selectConversation(contactID: string) {
    if (!conversationEnabled() || contactID === conversation.contactID) return;
    historyActions.reset();
    historyDialog?.close();
    forgetDialog?.close();
    conversationEpoch += 1;
    profiles.resetContact();
    contacts.select(contactID);
  }

  function showForgetContact() {
    if (!conversationEnabled() || conversation.contactID === '') return;
    settings.close();
    forgetDialog.show();
  }

  async function changeLocalHistory(
    selectedContact: string,
    messageID?: string,
  ) {
    const epoch = conversationEpoch;
    const result =
      messageID === undefined
        ? await historyActions.clear(selectedContact)
        : await historyActions.remove(selectedContact, messageID);
    if (result && acceptConversation(result, epoch, selectedContact)) {
      if (messageID === undefined) attachments.invalidate();
      historyDialog.close();
    }
  }

  async function forgetConversation(selectedContact: string) {
    if (
      !conversationEnabled() ||
      forgetting ||
      selectedContact === '' ||
      selectedContact !== conversation.contactID
    )
      return;
    historyActions.reset();
    historyDialog?.close();
    conversationEpoch += 1;
    const epoch = conversationEpoch;
    notice = '';
    const removed = await contacts.forget(selectedContact);
    if (epoch !== conversationEpoch || !mounted) return;
    forgetDialog.close();
    profiles.resetContact();
    if (!removed) {
      await refresh();
      notice =
        'Contact removal could not be confirmed. Check the saved contact before trying again. No new connection was started.';
    }
  }

  const invitationEnabled = $derived(
    native &&
      !busy &&
      status.storageState === 'unlocked' &&
      status.pairingAvailable,
  );
  const canStartInvitation = $derived(
    invitationEnabled &&
      !invitationBusy &&
      !hasPairingIdentity(pairing) &&
      $contactsState.contacts.length < 32 &&
      pairing.state !== 'connecting',
  );

  const hasContact = $derived(conversation.contactID !== '');
  const contactName = $derived(
    conversation.localName ||
      conversation.peerDisplayName ||
      'Approved contact',
  );
  const voiceCalls = $derived(
    $appPreferencesState.loaded && $appPreferencesState.value.voiceCalls,
  );
  const videoCalls = $derived(
    voiceCalls && $appPreferencesState.value.videoCalls,
  );
  const callContact = $derived(
    $contactsState.contacts.find(
      (contact) => contact.contactID === $callsState.current?.contactID,
    ),
  );
  $effect(() => {
    // A call that began over a relay holds this device's video back. Tell
    // the call store whenever the path changes so it can start once direct.
    const contact = callContact;
    if (!contact) return;
    void contact.path;
    untrack(() => calls.pathChanged(contact.contactID));
  });
  $effect(() => {
    // Read the selected contact's call view once voice calls are on. Later
    // changes arrive as call events from the desktop.
    const id = conversation.contactID;
    if (voiceCalls && id !== '' && status.storageState === 'unlocked')
      void calls.refresh(id);
  });
  const ownName = $derived.by(() => profile?.displayName || 'Your device');
  const savedPairingIsConversation = $derived(
    hasContact &&
      pairing.peerFingerprint === conversation.peerFingerprint &&
      pairing.state === 'reconnect-required',
  );
  const matchingContacts = $derived(
    $contactsState.contacts.filter(
      (contact) =>
        search === '' ||
        contactLabel(contact).toLowerCase().includes(search.toLowerCase()) ||
        contact.peerFingerprint.includes(search.toLowerCase()),
    ),
  );
  const connectionLabel = $derived(
    describeConnection(
      connecting ? 'connecting' : conversation.state,
      conversation.waitingForDirect || (connecting && status.directTrafficOnly),
    ),
  );

  const beginInvitation = (url: string, consent: boolean) =>
    pairings.create(url, consent);
  const openInvitation = (link: string, url: string, consent: boolean) =>
    pairings.join(link, url, consent);
  const stopInvitation = () => pairings.cancel();
  const startPairingEvents = () => pairings.start();
  const clearPairing = () => pairings.stop();
  const decidePairing = (
    requestID: string,
    approve: boolean,
    fingerprint = '',
  ) => pairings.decide(requestID, approve, fingerprint);

  async function refresh(
    method: StatusMethod = 'GetStatus',
    { reloadPreferences = true } = {},
  ) {
    if (busy) return;
    if (method === 'LockStorage' || method === 'UnlockStorage') {
      if (method === 'LockStorage') activation.clear();
      security.reset();
      clearPairing();
      clearConversation();
      clearProfile();
    }
    notice = '';
    const result = await session.refresh(method);
    if (!mounted || result === null) return;
    security.startup(result);
    void security.load();
    if (reloadPreferences) void appPreferences.load();
    if (result.storageState !== 'unlocked') {
      clearPairing();
      clearConversation();
      clearProfile();
      return;
    }
    void refreshLocalProfile();
    startPairingEvents();
    startConversationEvents();
  }

  function storageAction() {
    const unlock = status.storageState !== 'unlocked';
    if (unlock && status.requiresPassphrase) {
      security.begin('unlock');
      return;
    }
    void refresh(unlock ? 'UnlockStorage' : 'LockStorage');
  }

  function applySecurityStatus(result: Status) {
    if (!mounted) return;
    session.adopt(result);
    security.startup(result);
    clearPairing();
    clearConversation();
    clearProfile();
    if (result.storageState === 'unlocked') {
      void refreshLocalProfile();
      startPairingEvents();
      startConversationEvents();
    }
    void appPreferences.load();
  }
  function securityAction(operation: SecurityOperation) {
    if (!native || busy) return;
    if (operation === 'import') activation.clear();
    security.begin(operation);
  }

  function updatePreferences(value: Preferences) {
    preferences = value;
    applyPreferences(value);
    if (!savePreferences(value))
      notice =
        'Your appearance changed for this session. This device could not save the preference.';
  }

  onMount(() => {
    mounted = true;
    calls.listen();
    // Ring sounds need the audio output to have been started by a click or
    // key press. Only do that once voice calls are switched on.
    const unlockAudio = () => {
      if ($appPreferencesState.value.voiceCalls) primeAudio();
    };
    window.addEventListener('pointerdown', unlockAudio, true);
    window.addEventListener('keydown', unlockAudio, true);
    fileDrag.start();
    contacts.setVisible(!document.hidden);
    const stopActivation = activation.mount();
    const stopUpdates = updates.mount();
    const stopSession = session.mount(
      () => {
        void activation.ready();
        void fileDrag.ready();
        void refresh();
      },
      {
        storage: () => {
          security.reset();
          clearPairing();
          clearConversation();
          clearProfile();
        },
        visibility: (visible) => {
          contacts.setVisible(visible && !document.hidden && !settingsOpen);
          if (visible && conversationEnabled()) void contacts.reload();
          if (visible && conversationEnabled()) void attachments.reload();
          if (visible && conversationEnabled()) void relayChange.reload();
          if (visible && conversationEnabled()) void contactStorage.reload();
          if (visible && conversationEnabled()) void fileDrag.ready();
          if (visible && conversationEnabled()) void avatars.reload();
        },
      },
    );
    const media = window.matchMedia('(prefers-color-scheme: dark)');
    const updateSystemTheme = () => applyPreferences(preferences);
    media.addEventListener('change', updateSystemTheme);
    const keyboard = (event: KeyboardEvent) => {
      if ((event.ctrlKey || event.metaKey) && event.key === ',') {
        event.preventDefault();
        openSettings();
      }
    };
    window.addEventListener('keydown', keyboard);
    const recoverContacts = () => {
      if (conversationEnabled()) {
        contacts.setVisible(
          $sessionState.windowVisible && !document.hidden && !settingsOpen,
        );
        void contacts.reload();
        void attachments.reload();
        void relayChange.reload();
        void contactStorage.reload();
        void fileDrag.ready();
        void avatars.reload();
      }
    };
    window.addEventListener('focus', recoverContacts);
    window.addEventListener('online', recoverContacts);
    document.addEventListener('visibilitychange', recoverContacts);
    return () => {
      mounted = false;
      clearPairing();
      clearConversation();
      clearProfile();
      stopSession();
      stopActivation();
      stopUpdates();
      fileDrag.stop();
      appPreferences.stop();
      calls.destroy();
      window.removeEventListener('pointerdown', unlockAudio, true);
      window.removeEventListener('keydown', unlockAudio, true);
      security.reset();
      media.removeEventListener('change', updateSystemTheme);
      window.removeEventListener('keydown', keyboard);
      window.removeEventListener('focus', recoverContacts);
      window.removeEventListener('online', recoverContacts);
      document.removeEventListener('visibilitychange', recoverContacts);
    };
  });

  const storageLabel = $derived(
    status.storageState === 'unlocked'
      ? 'Local storage unlocked'
      : status.storageState === 'locked'
        ? 'Local storage locked'
        : 'Local storage unavailable',
  );
  const online = $derived(native && status.storageState === 'unlocked');
  const headerTone = $derived(presenceTone(conversation.state, connecting));
  const selfTone: Tone = $derived(!native ? 'idle' : online ? 'ok' : 'danger');
  const footerTone: Tone = $derived(hasContact ? headerTone : selfTone);
  const footerLabel = $derived(
    hasContact
      ? connectionLabel
      : native
        ? online
          ? 'Online · no conversation session'
          : 'Offline · no conversation session'
        : 'No network session',
  );
  let composerInput = $state<HTMLTextAreaElement>();
  let messageHistory = $state<HTMLDivElement>();
  let copiedMessageID = $state('');
  let copyStatus = $state('');
  let copyFeedbackTimer: ReturnType<typeof setTimeout> | undefined;
  let copyOperation = 0;
  let newMessagesBelow = $state(false);
  let followingLatest = true;
  let historyContactID = '';
  let historyView: HTMLDivElement | undefined;
  let previousMessageIDs = new Set<string>();
  let historyUpdate = 0;

  function resetCopyFeedback() {
    copyOperation += 1;
    clearTimeout(copyFeedbackTimer);
    copyFeedbackTimer = undefined;
    copiedMessageID = '';
    copyStatus = '';
  }
  onDestroy(resetCopyFeedback);

  async function revealLatestMessages() {
    followingLatest = true;
    newMessagesBelow = false;
    const view = messageHistory;
    await tick();
    if (view && view === messageHistory) view.scrollTop = view.scrollHeight;
  }

  function trackHistoryScroll() {
    if (!messageHistory) return;
    followingLatest =
      messageHistory.scrollHeight -
        messageHistory.clientHeight -
        messageHistory.scrollTop <=
      32;
    if (followingLatest) newMessagesBelow = false;
  }

  // Capture the reader's position before Svelte changes the message DOM.
  // A visible existing entry also anchors pagination when older text is prepended.
  $effect.pre(() => {
    const view = messageHistory;
    const contactID = conversation.contactID;
    timeline;
    if (!view) return;
    const changedContact =
      contactID !== historyContactID || view !== historyView;
    if (changedContact) {
      historyContactID = contactID;
      historyView = view;
      followingLatest = true;
      newMessagesBelow = false;
      resetCopyFeedback();
    } else {
      const latestMessage = conversation.messages.at(-1);
      if (
        !followingLatest &&
        latestMessage?.direction === 'incoming' &&
        !previousMessageIDs.has(latestMessage.id)
      )
        newMessagesBelow = true;
    }
    previousMessageIDs = new Set(conversation.messages.map(({ id }) => id));
    const follow = followingLatest;
    const top = view.getBoundingClientRect().top;
    const anchor = Array.from(
      view.querySelectorAll(':scope > .message-bubble'),
    ).find((child) => child.getBoundingClientRect().bottom > top);
    const offset = anchor?.getBoundingClientRect().top;
    const update = ++historyUpdate;
    void tick().then(() => {
      if (messageHistory !== view || update !== historyUpdate) return;
      if (follow && followingLatest) view.scrollTop = view.scrollHeight;
      else if (anchor?.isConnected && offset !== undefined)
        view.scrollTop += anchor.getBoundingClientRect().top - offset;
    });
  });

  // Media, fonts, the attachment panel and window resizing can change the
  // visible height without a new message. Keep following only for bottom readers.
  $effect(() => {
    const view = messageHistory;
    if (!view) return;
    const sizes = new ResizeObserver(() => {
      if (followingLatest) view.scrollTop = view.scrollHeight;
    });
    const observeEntries = () => {
      sizes.disconnect();
      sizes.observe(view);
      for (const child of view.children) sizes.observe(child);
    };
    const entries = new MutationObserver(observeEntries);
    entries.observe(view, { childList: true });
    observeEntries();
    return () => {
      sizes.disconnect();
      entries.disconnect();
    };
  });

  async function copyMessage(id: string, text: string) {
    const contactID = conversation.contactID;
    resetCopyFeedback();
    const operation = copyOperation;
    try {
      await copyText(text);
      if (conversation.contactID !== contactID || operation !== copyOperation)
        return;
      copiedMessageID = id;
      copyStatus = 'Message copied.';
      copyFeedbackTimer = setTimeout(() => {
        copiedMessageID = '';
        copyStatus = '';
        copyFeedbackTimer = undefined;
      }, 2000);
    } catch {
      if (conversation.contactID === contactID && operation === copyOperation)
        notice =
          'Copy is unavailable. Select the message text and press Ctrl+C to copy it.';
    }
  }

  async function openRepository() {
    const url = 'https://github.com/bigsk1/whatsup';
    if (!native) {
      window.open(url, '_blank', 'noopener,noreferrer');
      return;
    }
    try {
      await Browser.OpenURL(url);
    } catch {
      notice =
        'The browser could not be opened. Visit github.com/bigsk1/whatsup.';
    }
  }

  async function openReleasePage(): Promise<string> {
    if (!native) {
      window.open(releasePage, '_blank', 'noopener,noreferrer');
      return '';
    }
    try {
      await Browser.OpenURL(releasePage);
      return '';
    } catch {
      return 'The browser could not be opened. Visit github.com/bigsk1/whatsup/releases.';
    }
  }

  async function openSidebarReleasePage() {
    const error = await openReleasePage();
    if (error) notice = error;
  }

  function insertEmoji(emoji: string) {
    if (!messageInputAllowed || busy) return;
    const contactID = conversation.contactID;
    const start = composerInput?.selectionStart ?? draft.length;
    const end = composerInput?.selectionEnd ?? draft.length;
    const next = draft.slice(0, start) + emoji + draft.slice(end);
    if (next.length > 16 * 1024) return;
    contacts.setDraft(contactID, next);
    void tick().then(() => {
      if (!composerInput || conversation.contactID !== contactID) return;
      const caret = start + emoji.length;
      composerInput.focus();
      composerInput.setSelectionRange(caret, caret);
    });
  }
</script>

<svelte:head><title>WhatsUp — Your conversations, closer</title></svelte:head>
<ImageViewer
  image={attachmentsSelected ? $attachmentsState.image : null}
  onclose={() => attachments.closeImage()}
/>
<span class="sr-only" role="status" aria-live="polite" aria-atomic="true">
  {copyStatus}
</span>

<a href="#conversation" class="skip-link" hidden={settingsOpen}>
  Skip to conversation
</a>
<div class="app-shell" hidden={settingsOpen}>
  <aside class="contacts-panel" aria-labelledby="contacts-heading">
    <header class="sidebar-brand">
      <Logo size="2.6rem" label="WhatsUp" />
      <div class="wordmark">
        <h1 id="contacts-heading">WhatsUp<span>.</span></h1>
        <small>Private &amp; encrypted</small>
      </div>
      <button
        class="icon-button accent"
        aria-label="New conversation"
        disabled={!canStartInvitation}
        onclick={() => invitationDialog.show()}
        title={canStartInvitation
          ? 'Start a conversation'
          : 'Go online to create or join a private invitation'}
      >
        <Icon name="plus" />
      </button>
    </header>
    <label class="search-box">
      <Icon name="search" size="1.1em" /><span class="sr-only">
        Filter contacts
      </span><input
        type="search"
        placeholder="Filter contacts"
        bind:value={search}
        maxlength="100"
      />{#if search}<button
          aria-label="Clear filter"
          class="clear-search"
          onclick={() => (search = '')}
        >
          <Icon name="close" size="1em" />
        </button>{/if}
    </label>
    <div class="contacts-list-label">
      <span>Chats</span><span class="count">
        {$contactsState.contacts.length}
      </span>
    </div>
    <div class="contacts-scroll">
      {#if matchingContacts.length > 0}
        <ContactList
          contacts={matchingContacts}
          selectedID={conversation.contactID}
          onselect={selectConversation}
          photoURLs={contactPhotos}
        />
      {:else}
        <div class="empty-contacts">
          <div class="empty-art" aria-hidden="true">
            <Icon name={search ? 'search' : 'users'} />
          </div>
          <h2>
            {search ? 'No matching contacts' : 'Your people go here'}
          </h2>
          <p>
            {search
              ? `No contacts match “${search}”.`
              : 'Invite someone you trust. Each chat is private between the two of you.'}
          </p>
          {#if search}<button class="text-button" onclick={() => (search = '')}>
              Clear filter
            </button>{:else}<span class="subtle-pill">
              <Icon name="lock" size="1em" /> Invite only
            </span>{/if}
        </div>
      {/if}
    </div>
    {#if $updatesState.latest}
      <button
        class="update-notice"
        title="Open the release page on GitHub"
        onclick={openSidebarReleasePage}
      >
        <Icon name="info" size="1em" />
        <span>WhatsUp {$updatesState.latest} is available</span>
      </button>
    {/if}
    <footer class="device-footer">
      <Avatar
        name={ownName}
        seed={status.identityFingerprint || ownName}
        size="small"
        presence={selfTone}
        photoURL={$avatarState.snapshot?.ownURL ?? ''}
      />
      <div class="me">
        <strong>{ownName}</strong>
        <span>{native ? 'This device' : 'Browser preview'}</span>
      </div>
      <button
        class="icon-button"
        aria-label="Open settings"
        title="Settings (Ctrl+,)"
        onclick={openSettings}
      >
        <Icon name="settings" />
      </button>
    </footer>
  </aside>

  <main id="conversation" class="conversation-panel" tabindex="-1">
    <header class="conversation-header">
      <div class="header-identity">
        {#if hasContact}
          <Avatar
            name={contactName}
            seed={conversation.peerFingerprint}
            size="large"
            presence={headerTone}
            photoURL={contactPhotos[conversation.contactID] ?? ''}
          />
        {:else}
          <span class="header-logo"><Logo size="2.75rem" /></span>
        {/if}
        <div>
          <h2>
            {hasContact ? contactName : 'Your conversations, closer'}
          </h2>
          <p class="header-meta">
            {#if hasContact}<span class="status-pill tone-{headerTone}">
                <span class="status-dot"></span><span>{connectionLabel}</span>
              </span><span aria-label="Conversation connection path">
                · {conversation.path}
              </span>{:else}<span>A private space. A familiar face.</span>{/if}
          </p>
        </div>
      </div>
      <div class="conversation-actions">
        {#if hasContact && conversation.canConnect && !conversation.paused}
          <button
            class="primary-button compact"
            disabled={connecting || pausing || busy}
            onclick={() => void connectConversation()}
          >
            <Icon name="plug" size="1.1em" /><span class="label-text">
              {connecting ? 'Connecting…' : 'Connect'}
            </span>
          </button>
        {/if}
        {#if hasContact && native && conversation.state !== 'peer-removed' && !conversation.paused}
          <CallButton
            name={contactName}
            view={$callsState.views[conversation.contactID]}
            {voiceCalls}
            inCall={$callsState.current !== null}
            busy={$callsState.busy}
            onrequest={() => callConfirm.show()}
          />
          <CallButton
            video
            name={contactName}
            view={$callsState.views[conversation.contactID]}
            {voiceCalls}
            {videoCalls}
            inCall={$callsState.current !== null}
            busy={$callsState.busy}
            onrequest={() => callConfirm.show(true)}
          />
        {/if}
        {#if hasContact && conversation.state !== 'peer-removed'}
          <button
            type="button"
            class="icon-button"
            aria-label={conversation.paused
              ? 'Resume connection'
              : 'Pause connection'}
            title={conversation.paused
              ? 'Resume this contact’s connection'
              : 'Pause only this contact’s connection'}
            aria-busy={pausing}
            disabled={busy || pausing}
            onclick={() =>
              void contacts.setPaused(
                conversation.contactID,
                !conversation.paused,
              )}
          >
            <Icon name={conversation.paused ? 'play' : 'pause'} />
          </button>
        {/if}
        {#if hasContact}
          <button
            class="icon-button"
            aria-label="Clear history…"
            title="Clear history…"
            disabled={busy || $historyState.busy}
            onclick={() => historyDialog.show()}
          >
            <Icon name="eraser" />
          </button>
          <button
            class="icon-button"
            aria-label="Forget contact…"
            title="Forget contact…"
            disabled={busy}
            onclick={showForgetContact}
          >
            <Icon name="forget" />
          </button>
          <span class="divider" aria-hidden="true"></span>
        {/if}
        <button
          class="secondary-button compact power-button"
          class:online={status.storageState === 'unlocked'}
          class:offline={status.storageState !== 'unlocked'}
          disabled={!native || busy}
          title={status.storageState === 'unlocked'
            ? 'Disconnect and lock local data'
            : 'Unlock local data and reconnect'}
          onclick={storageAction}
        >
          <Icon name="power" size="1.1em" /><span class="label-text">
            {status.storageState === 'unlocked' ? 'Go offline' : 'Go online'}
          </span>
        </button>
        <button
          class="icon-button"
          aria-label="About this build"
          title="About WhatsUp"
          onclick={() => aboutDialog.showModal()}
        >
          <Icon name="info" />
        </button>
      </div>
    </header>

    {#if notice || $sessionState.notice}
      <div class="notice" role="alert">
        <Icon name="info" />
        <p>{notice || $sessionState.notice}</p>
        {#if native}<button
            class="text-button"
            onclick={() => refresh()}
            disabled={busy}
          >
            Try again
          </button>{/if}<button
          class="icon-button"
          aria-label="Dismiss notice"
          onclick={() => (notice = '')}
        >
          <Icon name="close" />
        </button>
      </div>
    {/if}

    {#if conversationNotice}
      <div class="notice" role="alert">
        <Icon name="info" />
        <p>{conversationNotice}</p>
        <button
          class="text-button"
          onclick={() => void contacts.reloadLatest()}
        >
          Try again
        </button>
        <button
          class="icon-button"
          aria-label="Dismiss conversation notice"
          onclick={() => contacts.dismissNotice()}
        >
          <Icon name="close" />
        </button>
      </div>
    {/if}

    {#if pairing.state === 'pending' || (pairing.state === 'reconnect-required' && !savedPairingIsConversation)}
      <div class="notice" role="status">
        <Icon name="shield" />
        <p>
          {pairingNotice ||
            (pairing.state === 'reconnect-required'
              ? 'This saved setup cannot reconnect yet. Discard it to use a new invitation.'
              : 'Contact setup is incomplete. No conversation is active. Discard this setup to use a new invitation.')}
        </p>
        <button
          class="text-button"
          disabled={actionRequest === pairing.requestID &&
            actionKind === 'deny'}
          onclick={() => void decidePairing(pairing.requestID, false)}
        >
          Discard setup
        </button>
      </div>
    {/if}
    {#if pairing.state === 'completed' && !hasContact}
      <div class="notice" role="status">
        <Icon name="shield" />
        <p>Contact approved. Waiting for the saved conversation.</p>
      </div>
    {/if}

    {#if hasContact}
      <section class="message-space" aria-label="Conversation">
        {#if conversation.paused}
          <p class="connection-notice tone-idle" role="status">
            <Icon name="pause" /><span>
              This connection is paused. Resume it to send and receive messages
              and files. Your saved history and files stay available.
            </span>
          </p>
        {:else if conversation.state === 'peer-removed'}
          <p class="connection-notice tone-danger" role="status">
            <Icon name="forget" /><span>
              This contact removed you. Messaging and automatic reconnect have
              stopped. Your saved history and files stay on this device.
            </span>
          </p>
        {:else if conversation.state === 'identity-changed'}
          <p class="connection-notice tone-danger" role="alert">
            <Icon name="warning" /><span>
              Your contact's identity could not be verified. The connection
              stopped; your saved contact was not changed.
            </span>
          </p>
        {:else if conversation.state === 'update-required'}
          <p class="connection-notice tone-danger" role="alert">
            <Icon name="reload" /><span>
              Update required: update both devices to the latest WhatsUp
              version, then choose Connect. Your saved contact and queued
              messages are retained.
            </span>
          </p>
        {:else if conversation.state === 'route-unavailable'}
          <p class="connection-notice tone-danger" role="alert">
            <Icon name="globe" /><span>
              The approved connection route could not be reached. Check the
              connection service and choose Connect to retry. Your queued
              messages and saved contact are retained.
            </span>
          </p>
        {:else if conversation.state === 'authentication-failed'}
          <p class="connection-notice tone-danger" role="alert">
            <Icon name="key" /><span>
              The saved contact could not authenticate. Check that both apps use
              compatible builds and their device clocks are correct. WhatsUp
              will retry; your saved contact has not been replaced.
            </span>
          </p>
        {:else if conversation.state === 'capacity-reached'}
          <p class="connection-notice tone-danger" role="alert">
            <Icon name="warning" /><span>
              This device's local message storage is full. New messages cannot
              be saved. Existing history and queued messages are retained.
            </span>
          </p>
        {:else if conversation.state === 'peer-capacity-reached'}
          <p class="connection-notice tone-danger" role="alert">
            <Icon name="warning" /><span>
              Your contact's message storage is full. Automatic retries stopped.
              Your undelivered messages remain queued on this device; they have
              not been marked delivered.
            </span>
          </p>
        {:else if conversation.state === 'connecting'}
          <p class="connection-notice tone-warn" role="status">
            <Icon name="wifi" /><span>
              {#if conversation.waitingForDirect}
                Waiting for a direct connection. Both apps need to be online and
                able to connect directly. Messages stay queued until a direct
                connection is available.
              {:else}
                Waiting for their device. Both apps need to be online. Retries
                slow down after several minutes; Go offline stops them.
              {/if}
            </span>
          </p>
        {:else if conversation.state !== 'connected'}
          <p class="connection-notice tone-danger" role="status">
            <Icon name="wifiOff" /><span>
              {conversation.canSend
                ? 'You are offline. Messages stay encrypted on this device until your contact reconnects.'
                : 'Connect to authenticate your saved contact before opening this conversation.'}
            </span>
          </p>
        {/if}
        <div
          bind:this={messageHistory}
          class="message-history"
          onscroll={trackHistoryScroll}
          role="log"
          aria-label="Messages"
          aria-busy={Boolean(
            $contactsState.loadingPages[conversation.contactID],
          )}
          aria-live="polite"
          aria-relevant="additions text"
        >
          {#if conversation.messages.length > 100}
            <button
              type="button"
              class="text-button"
              disabled={$contactsState.loadingPages[conversation.contactID]}
              onclick={() => void contacts.reloadLatest()}
            >
              Reload latest messages
            </button>
          {/if}
          {#if $contactsState.pages[conversation.contactID]?.hasMore}
            <button
              type="button"
              class="text-button"
              disabled={$contactsState.loadingPages[conversation.contactID]}
              onclick={() => void contacts.loadOlder()}
            >
              {$contactsState.loadingPages[conversation.contactID]
                ? 'Loading history…'
                : 'Load older messages'}
            </button>
          {/if}
          {#each timeline as entry (entry.key)}
            {#if entry.kind === 'message'}
              {@const message = entry.message}
              <article
                class="message-bubble"
                class:outgoing={message.direction === 'outgoing'}
                aria-label={message.direction === 'outgoing'
                  ? 'Your message'
                  : 'Contact message'}
              >
                <p class="message-text" dir="auto">{message.text}</p>
                <footer>
                  <button
                    class="text-button"
                    aria-label="Copy message"
                    title="Copy message text"
                    onclick={() => void copyMessage(message.id, message.text)}
                  >
                    <Icon name="copy" size="1em" />{copiedMessageID ===
                    message.id
                      ? 'Copied'
                      : 'Copy'}
                  </button>
                  <button
                    class="text-button"
                    aria-label="Delete local message"
                    disabled={busy || $historyState.busy}
                    onclick={() => historyDialog.show(message.id)}
                  >
                    Delete locally
                  </button>
                  <time datetime={message.createdAt}>
                    {new Date(message.createdAt).toLocaleTimeString([], {
                      hour: '2-digit',
                      minute: '2-digit',
                    })}
                  </time>
                  {#if message.direction === 'outgoing'}
                    <span
                      class="delivery-status"
                      class:delivered={message.delivered}
                    >
                      <Icon
                        name={message.delivered ? 'checks' : 'check'}
                        size="1.1em"
                      />{message.delivered ? 'Delivered' : 'Queued'}
                    </span>
                  {/if}
                </footer>
              </article>
            {:else}
              <InlineAttachment
                item={entry.attachment}
                busy={$attachmentsState.busy}
                video={$attachmentsState.videos[entry.attachment.id] ?? ''}
                saved={Boolean($attachmentsState.saved[entry.attachment.id])}
                onpreview={(item) => void attachments.preview(item)}
                onsave={(item) => void attachments.save(item)}
                onreveal={(item) => void attachments.reveal(item)}
                ondelete={(item) => attachments.requestDelete(item)}
              />
            {/if}
          {:else}
            <div class="conversation-empty">
              <Logo size="3.5rem" />
              <p>
                {messageInputAllowed
                  ? 'Your conversation is ready. Write the first message.'
                  : conversation.paused
                    ? 'Your connection is paused. Resume it when you are ready.'
                    : 'Your contact is saved. Messages become available after authentication.'}
              </p>
            </div>
          {/each}
        </div>
        {#if newMessagesBelow}
          <button
            type="button"
            class="text-button new-message-cue"
            aria-label="Show new messages"
            onclick={() => void revealLatestMessages()}
          >
            New message ↓
          </button>
        {/if}
        {#if status.attachmentsAvailable}
          {#key conversation.contactID}
            <AttachmentPanel
              inlineMedia={true}
              dragActive={$fileDragState}
              items={attachmentsSelected ? $attachmentsState.items : []}
              wireAllowed={attachmentWireAllowed}
              stageAllowed={attachmentStageAllowed}
              wireNotice={conversation.paused
                ? 'This connection is paused. Resume it to transfer files. Saved files remain available.'
                : conversation.state === 'connected' &&
                    conversation.peerProtocol === 3
                  ? 'Text messaging works with this device. It needs an update for attachments; local drafts and queued files are kept.'
                  : ''}
              drafts={attachmentsSelected ? $attachmentsState.drafts : []}
              busy={$attachmentsState.busy}
              notice={attachmentsSelected ? $attachmentsState.notice : ''}
              videos={attachmentsSelected ? $attachmentsState.videos : {}}
              saved={attachmentsSelected ? $attachmentsState.saved : {}}
              autoAcceptImages={attachmentsSelected &&
                $attachmentsState.autoAcceptImages}
              hasMore={attachmentsSelected && $attachmentsState.hasMore}
              onolder={() => void attachments.older()}
              onpick={(original) => void attachments.pick(original)}
              onpaste={() => void attachments.paste()}
              onsend={(draft, allow) => void attachments.send(draft, allow)}
              ondiscard={(draft) => void attachments.discard(draft)}
              ondecision={(item, action) =>
                void attachments.decision(item, action)}
              onautoaccept={(enabled) =>
                void attachments.setAutoAccept(enabled)}
              onpreview={(item) => void attachments.preview(item)}
              onsave={(item) => void attachments.save(item)}
              onreveal={(item) => void attachments.reveal(item)}
              ondelete={(item) => attachments.requestDelete(item)}
            />
          {/key}
        {/if}
      </section>
    {:else}
      <section class="welcome-space" aria-labelledby="welcome-heading">
        <div class="welcome-logo"><Logo size="100%" /></div>
        <span class="eyebrow welcome-kicker">
          Good conversations start here
        </span>
        <h2 id="welcome-heading">
          Less noise.<br />More <span>connection.</span>
        </h2>
        <p class="welcome-description">
          A space for real conversations with the people you trust. Every chat
          is encrypted between your two devices.
        </p>
        <div class="welcome-action">
          <button
            class="primary-button"
            disabled={!canStartInvitation}
            onclick={() => invitationDialog.show()}
            title="Unlock storage to create or join a private invitation"
          >
            <Icon name="plus" /> Start a conversation
          </button>
          <p>
            {native && status.storageState === 'unlocked'
              ? 'Create or join a private invitation to approve your contact.'
              : 'Choose Go online to reconnect or start a private invitation in the desktop app.'}
          </p>
        </div>
        <div class="welcome-details">
          <span>
            <Icon name="users" size="1em" /> Private one-on-one chats
          </span><span>
            <Icon name="lock" size="1em" /> You choose who joins
          </span><span>
            <Icon name="image" size="1em" /> Photos, videos and files
          </span>
        </div>
      </section>
    {/if}

    <div class="composer-area">
      <div
        class="composer"
        aria-label={hasContact
          ? 'Message composer'
          : 'Message composer unavailable'}
      >
        <button
          class="icon-button"
          aria-label={status.attachmentsAvailable && hasContact
            ? 'Choose attachment'
            : 'Attach file unavailable'}
          title="Attach a photo, video or file"
          disabled={!status.attachmentsAvailable ||
            !attachmentStageAllowed ||
            !hasContact ||
            busy ||
            $attachmentsState.busy}
          onclick={() => void attachments.pick(false)}
        >
          <Icon name="attach" />
        </button><textarea
          bind:this={composerInput}
          aria-label={hasContact
            ? 'Message'
            : 'Message unavailable without an approved contact'}
          placeholder={conversation.paused
            ? 'Resume this connection to write a message…'
            : messageInputAllowed
              ? 'Write a message…'
              : hasContact
                ? 'Connect to open this conversation…'
                : 'Your next conversation starts here…'}
          disabled={!messageInputAllowed || busy}
          value={draft}
          oninput={(event) =>
            contacts.setDraft(
              conversation.contactID,
              event.currentTarget.value,
            )}
          maxlength={16 * 1024}
          onpaste={(event) => {
            if (
              status.attachmentsAvailable &&
              attachmentStageAllowed &&
              event.clipboardData?.types.includes('Files')
            ) {
              event.preventDefault();
              void attachments.paste();
            }
          }}
          onkeydown={(event) => {
            if (
              event.key === 'Enter' &&
              !event.shiftKey &&
              !event.isComposing
            ) {
              event.preventDefault();
              void queueMessage();
            }
          }}
          rows="1"></textarea><EmojiPicker
          disabled={!messageInputAllowed || busy}
          onpick={insertEmoji}
        /><button
          class="send-button"
          aria-label={hasContact ? 'Send message' : 'Send message unavailable'}
          disabled={!messageInputAllowed ||
            sending ||
            busy ||
            !validMessageText(draft)}
          onclick={() => void queueMessage()}
        >
          <Icon name="send" />
        </button>
      </div>
      <p class="composer-caption">
        {#if hasContact && messageInputAllowed && status.attachmentsAvailable}<Icon
            name="dragDrop"
            size="1.1em"
          />{/if}
        {hasContact
          ? conversation.paused
            ? 'Connection paused. Resume it when you are ready to chat.'
            : messageInputAllowed
              ? status.attachmentsAvailable
                ? 'Enter to send · Shift+Enter for a new line · Drop a file anywhere to attach it.'
                : 'Enter to send · Shift+Enter for a new line. Queued messages stay here until your contact receives them.'
              : 'Connect to authenticate your contact. Nothing is sent before verification.'
          : 'No contact selected. Nothing is sent or queued.'}
      </p>
    </div>
    <footer class="network-footer">
      <span class="connection-chip tone-{footerTone}">
        <span class="status-dot"></span>{footerLabel}
      </span><span>
        <Icon name={online ? 'unlock' : 'lock'} size="1.1em" />
        {storageLabel}
      </span><button
        type="button"
        class="build-label"
        title="Open WhatsUp on GitHub"
        aria-label="Open WhatsUp on GitHub"
        onclick={() => void openRepository()}
      >
        {native
          ? `v${status.version}`
          : 'Browser preview · desktop actions unavailable'}
      </button>
    </footer>
  </main>
</div>

<CallConfirmDialog
  bind:this={callConfirm}
  contactID={conversation.contactID}
  name={contactName}
  {voiceCalls}
  {videoCalls}
  inCall={$callsState.current !== null}
  busy={$callsState.busy || $appPreferencesState.busy}
  onstart={(id, video) => void calls.start(id, video)}
  onenable={(video) =>
    void appPreferences.save({
      ...$appPreferencesState.value,
      voiceCalls: true,
      ...(video ? { videoCalls: true } : {}),
    })}
/>

<CallOverlay
  call={$callsState.current}
  name={callContact ? contactLabel(callContact) : 'Approved contact'}
  seed={callContact?.peerFingerprint ?? ''}
  photoURL={callContact ? (contactPhotos[callContact.contactID] ?? '') : ''}
  path={callContact?.path ?? 'Unknown'}
  notice={$callsState.notice}
  busy={$callsState.busy}
  camera={$callsState.camera}
  cameraHeld={$callsState.cameraHeld}
  remotePicture={$callsState.remotePicture}
  onanswer={(call, video) => void calls.answer(call, video)}
  onend={(call) => void calls.end(call)}
  onmute={(call) => void calls.toggleMute(call)}
  oncamera={(call, overRelay) => void calls.toggleCamera(call, overRelay)}
  oncanvas={(canvas) => calls.setVideoCanvas(canvas)}
  localStream={() => calls.localStream()}
  ondismiss={() => calls.dismissNotice()}
  readStats={() => calls.stats()}
/>

<DeleteAttachmentDialog
  target={$attachmentsState.deleteTarget}
  busy={$attachmentsState.busy}
  notice={$attachmentsState.notice}
  onconfirm={() => void attachments.confirmDelete()}
  oncancel={() => attachments.cancelDelete()}
/>

<SettingsDialog
  bind:this={settings}
  {status}
  {preferences}
  {native}
  {busy}
  appPreferences={$appPreferencesState}
  onapppreferences={(value) => void saveAppPreferences(value)}
  onreloadapppreferences={() => void appPreferences.load()}
  updateNotice={$updatesState}
  onrefreshupdates={() => void updates.refresh()}
  onopenrelease={openReleasePage}
  security={$securityState}
  onsecurity={securityAction}
  onreloadsecurity={() => void security.load()}
  relay={$relayState}
  contactStorage={$contactStorageState}
  oncontactstorage={(id) => contactStorage.select(id)}
  onreloadstorage={() => void contactStorage.reload()}
  onrelay={relayActions}
  onpreferences={updatePreferences}
  onstorage={storageAction}
  canForget={hasContact && status.storageState === 'unlocked'}
  onforget={showForgetContact}
  onopenchange={settingsChanged}
  {profile}
  {profileLoading}
  {profileSaving}
  {profileNotice}
  onsaveprofile={(value) => void updateProfile(value)}
  avatars={$avatarState}
  onchooseavatar={() => void avatars.choose()}
  onremoveavatar={() => void avatars.remove()}
  onavatarpreferences={(share, show) => void avatars.preferences(share, show)}
  onreloadavatars={() => void avatars.reload(true)}
  {conversation}
  {contactSaving}
  {contactNotice}
  onsavecontact={(contactID, name) => void updateContactName(contactID, name)}
/>

<RelayApprovalDialog
  snapshot={$relayState.snapshot}
  supported={$relayState.capabilities.contactControlsSupported ||
    $relayState.manual}
  loaded={$relayState.loaded}
  busy={$relayState.busy || busy}
  consent={$relayState.approvalConsent}
  notice={$relayState.notice}
  onconsent={relayChange.setApprovalConsent}
  onapprove={(id) => void relayChange.approve(id)}
  ondecline={(id) => void relayChange.decline(id)}
  onreload={() => void relayChange.reload()}
/>

<PassphraseDialog
  operation={$securityState.operation}
  busy={$securityState.busy}
  notice={$securityState.notice}
  requiresPassphrase={$securityState.operation === 'repair'
    ? $securityState.summary.requiresPassphrase
    : status.requiresPassphrase}
  backupAttention={$securityState.summary.backupAttention}
  backupRepairAvailable={$securityState.summary.backupRepairAvailable}
  onsubmit={(current, secret) => void security.submit(current, secret)}
  oncancel={security.cancel}
  onrepair={() => securityAction('repair')}
/>
<RecoveryDialog
  preview={$securityState.operation === 'import-confirm'
    ? $securityState.preview
    : null}
  busy={$securityState.busy}
  notice={$securityState.notice}
  onconfirm={(secret, required, replace) =>
    void security.commit(secret, required, replace)}
  oncancel={security.cancel}
/>

<ForgetContactDialog
  bind:this={forgetDialog}
  contactID={conversation.contactID}
  enabled={native && !busy && status.storageState === 'unlocked'}
  busy={forgetting}
  onconfirm={(contactID) => void forgetConversation(contactID)}
/>

<HistoryDialog
  bind:this={historyDialog}
  contactID={conversation.contactID}
  enabled={native && !busy && status.storageState === 'unlocked'}
  busy={$historyState.busy}
  notice={$historyState.notice}
  onconfirm={(contactID, messageID) =>
    void changeLocalHistory(contactID, messageID)}
/>

<PairingDialog
  suspended={settingsOpen}
  status={pairing}
  busy={actionRequest === pairing.requestID && actionKind !== ''}
  denying={actionRequest === pairing.requestID && actionKind === 'deny'}
  error={pairingNotice}
  onapprove={(requestID, fingerprint) =>
    void decidePairing(requestID, true, fingerprint)}
  ondeny={(requestID) => void decidePairing(requestID, false)}
/>

<InvitationDialog
  suspended={settingsOpen}
  bind:this={invitationDialog}
  enabled={invitationEnabled}
  {pairing}
  oncreate={beginInvitation}
  onjoin={openInvitation}
  oncancel={stopInvitation}
/>

<dialog
  bind:this={aboutDialog}
  aria-labelledby="about-title"
  class="settings-dialog about-dialog"
>
  <div class="dialog-heading">
    <div class="dialog-title">
      <Logo size="2.75rem" />
      <div>
        <p class="eyebrow">Say something real</p>
        <h2 id="about-title">About WhatsUp</h2>
      </div>
    </div>
    <button
      class="icon-button"
      aria-label="Close about"
      onclick={() => aboutDialog.close()}
    >
      <Icon name="close" />
    </button>
  </div>
  <div class="dialog-body">
    <p>
      WhatsUp is being built for private, one-to-one conversations on Windows
      and Linux.
    </p>
    <div class="build-notice">
      <Icon name="info" />
      <p>
        Pairing requires your chosen connection service and explicit consent.
        Messages and attachments use approved contact credentials. Files require
        receiver approval and are never opened automatically.
      </p>
    </div>
    <p class="muted small">
      Both devices need to be running to exchange messages. Your selected
      connection service learns your IP address and availability and may relay
      encrypted traffic. Enable Direct traffic only on both devices to block
      conversation traffic over DERP and Tailscale peer relays. In OS-only mode,
      launch opens local storage and reconnects saved contacts automatically. Go
      online reconnects after you have gone offline; Connect retries a stopped
      contact connection. Go offline stops connections and locks local data
      while keeping saved contacts and history.
    </p>
    <p class="muted small">
      WhatsUp keeps redacted troubleshooting logs locally and has no analytics
      or remote crash reporting. On Windows it uses the system WebView2 with its
      own cookies and storage, separate from Edge. Optional WebView2 diagnostics
      follow Windows privacy settings; required Microsoft diagnostics may still
      occur. Linux uses WebKitGTK, whose diagnostic behavior is different.
    </p>
    <button
      class="secondary-button"
      onclick={() => {
        aboutDialog.close();
        openSettings();
      }}
    >
      <Icon name="palette" /> Personalize your space
    </button>
  </div>
  <div class="dialog-footer">
    <span class="muted small">v{status.version}</span><button
      class="primary-button compact"
      onclick={() => aboutDialog.close()}
    >
      Got it
    </button>
  </div>
</dialog>
