# Versions and compatibility

WhatsUp's current version is **0.2.5**. A version identifies an application
revision.

## Application version and build identifier

The application version appears in Settings. A separate build identifier
distinguishes an exact rebuild of the same version. Release bundles may also
include checksums and a build manifest.

Rebuilding an application or updating documentation does not require a new
application version. Distinct delivered revisions can advance the patch
number, such as 0.0.6 to 0.0.7. Minor and major versions mark deliberate product
milestones rather than individual edits.

## Device and data compatibility

Use compatible builds on both devices. Voice and video calls need 0.2.0 or
newer on both devices. The current version supports text with
the previous messaging protocol; attachment and contact-control features need
compatible current builds. Older incompatible peers receive an authenticated
update notice instead of silently changing identity pins. Refresh both builds
for permanent attachment cancellation: an older build can retain its own
unfinished transfer until cleared locally. Acknowledged cancellation requires
0.0.13 or later on both devices; 0.0.11 and 0.0.12 have no durable cancellation
receipt, so a pending cancellation can remain across reconnects with those peers.

Pairing and saved-contact sessions in 0.2.2 require TLS 1.3 with P-384 and
ML-KEM-1024 (`SecP384r1MLKEM1024`). Standard 0.2.1 builds support this group
and can still connect to 0.2.2.

Use 0.2.3 or newer and turn on **Direct traffic only** on both devices to
block message, file and call traffic over DERP and Tailscale peer relays.
Version 0.2.4 fixes a reconnect stall when one device comes back online while
the other stays online.
Version 0.2.5 adds an optional daily check for a newer release. Once
**Check for new versions** is switched on, 0.2.4 and earlier cannot read this
device's saved behavior preferences until it is switched off again.

An application version is separate from the format of local encrypted data and
the network protocol. A newer version may upgrade local data. An older executable
may then be unable to open it, and replacing the executable alone does not
downgrade the stored data.

Before returning to WhatsUp 0.1.1 or earlier, resume any paused contacts. Those
versions do not understand the saved connection-pause setting.

Reconnecting or changing a display name does not change a device's identity.
Forgetting a contact preserves that device identity but removes its saved
association and conversation. Creating a new identity produces a new fingerprint.

## Releases

Each release includes SHA-256 checksums, which identify the file bytes, and
GitHub build attestations, which identify the source and the workflow that
built it. WhatsUp never downloads or installs an update itself; new versions
come from the releases page. **Settings → App behavior → Check for new
versions** can tell you when one is out.
Releases up to 0.1.2 were labelled previews.
