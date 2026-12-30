// The one place that says which pages the site has, in which order, and in which chapter.
//
// A page is `docs/guide/<slug>.md` (English) and `docs/guide/<slug>.de.md` (German), at the address
// /<slug>/ and /de/<slug>/. `source` names another file of the repo for the pages that live elsewhere.
// The label in the navigation is the title of the page itself; `topic` only says what the page is about.
//
// SLUGS.md is written from this file: `npm run slugs`.

/** The film of the home page. */
export const homeFilm = 'explorer-bring-back';

export const chapters = [
  {
    en: 'Start here',
    de: 'Hier anfangen',
    pages: [
      { slug: 'how-it-works', topic: 'How it works in five words' },
      { slug: 'install', topic: 'Install' },
      { slug: 'first-pool', topic: 'Your first pool' },
      { slug: 'second-device', topic: 'Add a second device' },
      { slug: 'your-files', topic: 'What happens to your files' },
    ],
  },
  {
    en: 'Every day',
    de: 'Jeden Tag',
    pages: [
      { slug: 'overview', topic: 'The overview' },
      { slug: 'tray-icon', topic: 'The tray icon' },
      { slug: 'conflicts', topic: 'One file, two versions' },
      { slug: 'pause', topic: 'Pause' },
      { slug: 'activity', topic: 'What happened, what is missing' },
      { slug: 'ignored-files', topic: 'Files that are not synced' },
      { slug: 'pool-devices', topic: 'Devices in a pool' },
      { slug: 'device-settings', topic: 'Settings of this device' },
      { slug: 'updates', topic: 'Updates' },
    ],
  },
  {
    en: 'Getting files back',
    de: 'Dateien zurückholen',
    pages: [
      { slug: 'deleted-file', topic: 'Find a deleted file' },
      { slug: 'older-version', topic: 'Get an older version of a file' },
      { slug: 'earlier-day', topic: 'Look at an earlier day' },
      { slug: 'where-versions-come-from', topic: 'Where versions come from' },
      { slug: 'without-the-hub', topic: 'Without the hub' },
      { slug: 'versions-command-line', topic: 'On the command line' },
    ],
  },
  {
    en: 'Hub and backup',
    de: 'Hub und Backup',
    pages: [
      { slug: 'need-a-hub', topic: 'Do I need a hub?' },
      { slug: 'set-up-a-hub', topic: 'Set up a hub' },
      { slug: 'turn-on-backups', topic: 'Turn on backups' },
      { slug: 'connect-to-hub', topic: 'Connect a device to the hub' },
      { slug: 'backup-schedule', topic: 'When backups run and how long they stay' },
      { slug: 'alerts', topic: 'Get told when something is wrong' },
      { slug: 'look-after-the-hub', topic: 'Look after the hub' },
      { slug: 'emergency', topic: 'Emergency: files without blackup' },
    ],
  },
  {
    en: 'Troubleshooting',
    de: 'Wenn etwas nicht geht',
    pages: [
      { slug: 'something-is-wrong', topic: 'Start here when something is wrong' },
      { slug: 'does-not-start', topic: 'blackup does not start' },
      { slug: 'devices-do-not-connect', topic: 'Devices do not find each other' },
      { slug: 'joining-does-not-finish', topic: 'Joining does not finish' },
      { slug: 'pool-error', topic: 'A pool shows an error' },
      { slug: 'versions-missing', topic: 'Earlier versions are missing' },
      { slug: 'tray-and-window', topic: 'Tray icon and window' },
    ],
  },
  {
    en: 'Reference',
    de: 'Nachschlagen',
    pages: [
      { slug: 'commands', topic: 'Commands' },
      { slug: 'configuration', topic: 'config.json and environment' },
      { slug: 'files-and-folders', topic: 'Files and folders' },
      { slug: 'states-and-messages', topic: 'States and messages' },
      { slug: 'limits', topic: 'Limits' },
      { slug: 'glossary', topic: 'Glossary' },
    ],
  },
  {
    en: 'Operation and development',
    de: 'Betrieb und Entwicklung',
    pages: [
      { slug: 'other-ways-to-install', topic: 'Other ways to install' },
      { slug: 'update-several-devices', topic: 'Update several devices' },
      { slug: 'go-back-or-uninstall', topic: 'Go back or uninstall' },
      { slug: 'architecture', topic: 'Architecture', source: 'docs/architecture' },
      { slug: 'development', topic: 'Developing blackup', source: 'docs/development' },
      // The four long documents the guide is made from. Release notes and the window point to them.
      { slug: 'gui', topic: 'The window, in full', source: 'docs/gui' },
      { slug: 'operation', topic: 'Operation, in full', source: 'docs/operation' },
      { slug: 'backup', topic: 'Backup, in full', source: 'docs/backup' },
      { slug: 'hub', topic: 'The hub, in full', source: 'docs/hub' },
    ],
  },
];
