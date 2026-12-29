import * as api from '../api';
import type { NotifyStatusView } from '../gen/model';
import { hubAnswered, knowHub, knownHub } from '../needs.svelte';
import { sharedTopicStore } from './topics.svelte';

/** asked: the hub that was asked, '' without one; if it cannot be read the one known so far. */
export type AlarmsView = NotifyStatusView & { asked?: string };

let newest = 0;

/**
 * The hub's address is a local file of the daemon, so reading it each time costs
 * nothing, and a hub changed on the command line is noticed too.
 */
async function load(): Promise<AlarmsView> {
  const mine = ++newest;
  const asked = await api.remoteShow().then((r) => r.target ?? '', knownHub);
  if (mine === newest && asked !== undefined) knowHub(asked);
  try {
    return { ...await api.notifyStatus(), asked };
  } catch (e) {
    if (mine === newest) hubAnswered();
    throw e;
  }
}

/** This device's alarms and the hub's: one request for the desktop glue and Messages together. */
export const alarmsStore = () => sharedTopicStore('alarms', load);
