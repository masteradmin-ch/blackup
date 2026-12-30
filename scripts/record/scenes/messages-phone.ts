// Sends messages to a phone. A server on this machine stands in for ntfy.sh: nothing is sent to it.
import { createServer } from 'node:http';
import type { AddressInfo } from 'node:net';
import { cli } from '../world.ts';
import type { Scene } from '../scene.ts';

export default {
  title: { en: 'Messages on the phone', de: 'Meldungen auf das Handy' },
  prepare: async (w) => {
    const ntfy = createServer(async (req, res) => {
      let body = '';
      for await (const part of req) body += part;
      res.end(JSON.stringify({ id: 'sent', event: 'message', topic: JSON.parse(body).topic }));
    });
    await new Promise<void>((r) => ntfy.listen(0, '127.0.0.1', r));
    const url = `http://127.0.0.1:${(ntfy.address() as AddressInfo).port}`;
    w.alsoShown[url] = 'https://ntfy.sh';
    w.atEnd(() => ntfy.close());
    cli(w.laptop, 'notify', 'set', 'ntfy', '--url', url);
  },
  from: () => '#/notifications',
  ready: ({ text }) => text('notify.noAlarms').waitFor(),
  play: async ({ camera, at, page, button }) => {
    const form = page.locator('section').filter({ has: at('channel-change-ntfy') }).last();
    await camera.hold(0.6);
    await camera.click(page.getByRole('tab').last());
    await camera.until('the ways', at('channel-change-ntfy'));
    await camera.hold(0.5);
    await camera.click(at('channel-change-ntfy'));
    await camera.hold(0.5);
    await camera.click(form.locator(button('notify.generateTopic')));
    await camera.hold(0.9);
    await camera.click(form.getByRole('checkbox').first());
    await camera.hold(0.6);
    await camera.click(form.locator(button('notify.test')));
    const sent = page.getByRole('status').filter({ hasText: 'ntfy' });
    await camera.until('it is sent', sent);
    await camera.moveTo(sent);
    camera.still();
    await camera.hold(2.2);
  },
} satisfies Scene;
