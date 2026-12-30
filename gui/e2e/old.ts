// A daemon of an earlier version: the daemon behind it, only with another API level in its status.
import { createServer, request } from 'node:http';
import { rmSync } from 'node:fs';
import { join } from 'node:path';
import type { E2ENode } from './cluster';

const socketOf = (n: E2ENode) => join(n.home, 'blackup.sock');

/** Answers in the place of n, whose own daemon must not run. The function it returns ends that. */
export async function oldDaemon(n: E2ENode, behind: E2ENode, apiLevel: number): Promise<() => Promise<void>> {
  const server = createServer((req, res) => {
    const on = request({ socketPath: socketOf(behind), method: req.method, path: req.url, headers: req.headers }, (answer) => {
      if (req.url !== '/v1/status') {
        res.writeHead(answer.statusCode ?? 500, answer.headers);
        res.flushHeaders();
        answer.pipe(res);
        return;
      }
      const parts: Buffer[] = [];
      answer.on('data', (b: Buffer) => parts.push(b));
      answer.on('end', () => {
        const status = { ...JSON.parse(Buffer.concat(parts).toString()), api_level: apiLevel };
        res.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify(status));
      });
    });
    on.on('error', () => res.destroy());
    res.on('close', () => on.destroy()); // the watch stream ends with the window
    req.pipe(on);
  });
  rmSync(socketOf(n), { force: true });
  await new Promise<void>((done) => server.listen(socketOf(n), done));
  return async () => {
    server.closeAllConnections();
    await new Promise((done) => server.close(done));
    rmSync(socketOf(n), { force: true });
  };
}
