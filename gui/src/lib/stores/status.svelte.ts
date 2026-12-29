import { status } from '../api';
import { sharedTopicStore } from './topics.svelte';

/** Name, ID and version of the running blackup: one request for all parts of the settings. The key: updateStore has the same topic. */
export const statusStore = () => sharedTopicStore('status', status, { retry: true, key: 'daemon' });
