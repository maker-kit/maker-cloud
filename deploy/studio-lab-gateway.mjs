import { createServer, request } from 'node:http';
import { readFileSync } from 'node:fs';

const [gateway, user, cam, iot, panel, storage, mode] = process.argv.slice(2);
const host = '127.0.0.1';
const authority = host + ':' + gateway;
const origin = 'http://' + authority;
const smoke = mode === 'smoke';
let result;

function json(response, status, value) {
  response.writeHead(status, { 'Content-Type': 'application/json', 'Cache-Control': 'no-store' });
  response.end(JSON.stringify(value));
}

function headers(source, names) {
  return Object.fromEntries(names.filter(name => source[name] !== undefined).map(name => [name, source[name]]));
}

const server = createServer(async (req, res) => {
  if (req.headers.host !== authority || (req.headers.origin && req.headers.origin !== origin)) {
    return json(res, 403, { code: 'invalid_origin' });
  }
  const url = new URL(req.url, origin);
  const path = url.pathname;
  if (path === '/healthz') return json(res, 200, { status: 'ok' });
  if (smoke && path === '/__smoke') {
    res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' });
    return res.end('<!doctype html><title>Studio lab</title><p>Studio lab</p><script type="module" src="/__script"></script>');
  }
  if (smoke && (path === '/__script' || path === '/__archive' || path === '/__cases')) {
    const name = { '/__script': 'studio-lab-smoke.mjs', '/__archive': 'fixtures/studio-cam/tabletop.cavo',
      '/__cases': 'fixtures/studio-cam/cases.json' }[path];
    res.writeHead(200, { 'Content-Type': path === '/__script' ? 'text/javascript' : 'application/octet-stream' });
    return res.end(readFileSync(new URL(name, import.meta.url)));
  }
  if (smoke && path === '/__setup') {
    try {
      const state = await (await fetch('http://' + host + ':' + panel + '/api/state')).json();
      if (!state.simulated || !state.claim) return json(res, 409, { code: 'claim_unavailable' });
      return json(res, 200, { device_id: state.device_id, claim_token: state.claim.token,
        storage_origin: 'http://' + host + ':' + storage });
    } catch {
      return json(res, 503, { code: 'panel_unavailable' });
    }
  }
  if (smoke && path === '/__result') {
    if (req.method === 'GET') return result ? json(res, 200, result) : json(res, 404, {});
    if (req.method !== 'POST' || req.headers.origin !== origin || result) return json(res, 405, {});
    try {
      let body = '';
      for await (const chunk of req) {
        body += chunk;
        if (body.length > 8192) return json(res, 413, {});
      }
      result = JSON.parse(body);
      return json(res, 200, {});
    } catch {
      return json(res, 400, {});
    }
  }
  const target = path === '/api/user' ? [user, '/mcp'] :
    path.startsWith('/api/cam/v1/cam/') ? [cam, path.slice('/api/cam'.length)] :
    path.startsWith('/api/iot/v1/') ? [iot, path.slice('/api/iot'.length)] : undefined;
  if (!target) return json(res, 404, {});
  const upstream = request({ hostname: host, port: target[0], path: target[1] + url.search, method: req.method,
    headers: { ...headers(req.headers, ['accept', 'authorization', 'content-type', 'content-length',
      'mcp-session-id', 'mcp-protocol-version']), origin: 'http://' + host + ':' + target[0] } }, reply => {
    res.writeHead(reply.statusCode, headers(reply.headers, ['content-type', 'content-length', 'mcp-session-id',
      'mcp-protocol-version', 'cache-control', 'etag', 'www-authenticate']));
    reply.on('error', () => res.destroy());
    reply.pipe(res);
  });
  upstream.on('error', () => res.headersSent ? res.destroy() : json(res, 502, {}));
  res.on('close', () => upstream.destroy());
  req.pipe(upstream);
});

server.on('upgrade', (req, socket, head) => {
  if (req.method !== 'GET' || req.url !== '/api/iot/v1/frames/ws' || req.headers.host !== authority ||
      req.headers.origin !== origin || req.headers.upgrade?.toLowerCase() !== 'websocket' ||
      req.headers['sec-websocket-version'] !== '13' || req.headers['sec-websocket-protocol'] ||
      !/^[A-Za-z0-9+/]{22}==$/.test(req.headers['sec-websocket-key'] || '')) {
    return socket.end('HTTP/1.1 403 Forbidden\r\nConnection: close\r\n\r\n');
  }
  const upstream = request({ hostname: host, port: iot, path: '/v1/frames/ws', headers: {
    ...headers(req.headers, ['sec-websocket-key', 'sec-websocket-version']), Connection: 'Upgrade',
    Upgrade: 'websocket', Origin: 'http://' + host + ':' + iot,
  } });
  upstream.setTimeout(5000, () => upstream.destroy());
  socket.on('error', () => upstream.destroy());
  socket.on('close', () => upstream.destroy());
  upstream.on('error', () => socket.destroy());
  upstream.on('response', reply => {
    reply.resume();
    socket.end('HTTP/1.1 ' + reply.statusCode + ' Rejected\r\nConnection: close\r\n\r\n');
  });
  upstream.on('upgrade', (reply, peer, upstreamHead) => {
    peer.setTimeout(0);
    peer.on('error', () => socket.destroy());
    peer.on('close', () => socket.destroy());
    socket.on('close', () => peer.destroy());
    socket.write('HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Accept: ' +
      reply.headers['sec-websocket-accept'] + '\r\n\r\n');
    if (head.length) peer.write(head);
    if (upstreamHead.length) socket.write(upstreamHead);
    socket.pipe(peer).pipe(socket);
  });
  upstream.end();
});

server.listen(Number(gateway), host);
