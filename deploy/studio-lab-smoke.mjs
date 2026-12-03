const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));
const hex = bytes => Array.from(bytes, value => value.toString(16).padStart(2, '0')).join('');
const hash = async bytes => 'sha256:' + hex(new Uint8Array(await crypto.subtle.digest('SHA-256', bytes)));
const random = () => hex(crypto.getRandomValues(new Uint8Array(16)));
const check = (condition, code) => { if (!condition) throw new Error(code); };
let stage = 'setup';

async function request(path, options = {}, status = 200) {
  const response = await fetch(path, { ...options, redirect: 'error', signal: AbortSignal.timeout(12000) });
  check(response.status === status, stage + '_http_' + response.status);
  return response;
}

async function signIn() {
  const headers = { Accept: 'application/json, text/event-stream', 'Content-Type': 'application/json' };
  let rpcId = 0;
  async function rpc(method, params, notification = false) {
    const response = await request('/api/user', { method: 'POST', headers,
      body: JSON.stringify({ jsonrpc: '2.0', ...(!notification && { id: ++rpcId }), method, params }) }, notification ? 202 : 200);
    if (notification) return;
    if (method === 'initialize') headers['Mcp-Session-Id'] = response.headers.get('Mcp-Session-Id');
    const text = await response.text();
    const payload = response.headers.get('Content-Type')?.startsWith('text/event-stream') ?
      text.split('\n').find(line => line.startsWith('data:'))?.slice(5) : text;
    const message = JSON.parse(payload);
    check(message.id === rpcId && !message.error && !message.result?.isError, 'user_mcp_rejected');
    return message.result;
  }
  const initialize = await rpc('initialize', { protocolVersion: '2025-03-26', capabilities: {},
    clientInfo: { name: 'studio-lab-browser', version: '1' } });
  check(initialize.serverInfo.name === 'maker-cloud/user' && headers['Mcp-Session-Id'], 'user_identity_invalid');
  headers['MCP-Protocol-Version'] = initialize.protocolVersion;
  const call = async (name, args) => {
    const value = await rpc('tools/call', { name, arguments: args });
    return value.structuredContent ?? JSON.parse(value.content[0].text);
  };
  try {
    await rpc('notifications/initialized', undefined, true);
    const credentials = { name: 'studio-lab-' + random().slice(0, 16), password: random() };
    await call('account.register', credentials);
    const session = await call('account.login', credentials);
    const profile = await call('account.get_profile', { token: session.token });
    check(profile.user_id === session.user_id && session.token, 'user_session_invalid');
    return session.token;
  } finally {
    await fetch('/api/user', { method: 'DELETE', headers, redirect: 'error' });
  }
}

async function camRun(authorization) {
  const fixture = (await (await request('/__cases')).json()).tabletop;
  const archive = await (await request('/__archive')).arrayBuffer();
  check(await hash(archive) === fixture.archive_sha256, 'archive_checksum');
  const header = { Authorization: authorization };
  stage = 'cam_upload';
  const uploaded = await (await request('/api/cam/v1/cam/archives', { method: 'POST', body: archive,
    headers: { ...header, 'Content-Type': 'application/vnd.cavo.project+zip' } }, 201)).json();
  check(uploaded.archive.sha256 === fixture.archive_sha256, 'cam_archive_mismatch');
  stage = 'cam_create';
  const task = await (await request('/api/cam/v1/cam/jobs', { method: 'POST',
    headers: { ...header, 'Content-Type': 'application/json' }, body: JSON.stringify({
      schema_version: 1, idempotency_key: random(), archive: uploaded.archive, source: fixture.source, sdk_version: '0.1.0',
      cam_request: { schemaVersion: 1, sourceRevision: fixture.source.revision, ...fixture.scope, toleranceMm: 0.05,
        machineProfile: { id: 'cavo-virtual-c-v1', version: '1' } },
    }) }, 202)).json();
  stage = 'cam_poll';
  const path = '/api/cam/v1/cam/jobs/' + task.job.job_id;
  const deadline = Date.now() + 15000;
  let completed;
  do {
    completed = await (await request(path, { headers: header })).json();
    if (!['queued', 'running'].includes(completed.status)) break;
    await sleep(100);
  } while (Date.now() < deadline);
  check(completed.status === 'succeeded' && completed.imported_source.head_token === fixture.source.head_token, 'cam_failed');
  stage = 'cam_artifact';
  const artifacts = {};
  for (const kind of ['plan', 'preview', 'job']) {
    const item = completed.artifacts.find(value => value.kind === kind);
    check(item?.physical_machine === false && item.download.method === 'GET' &&
      '/api/cam' + item.download.url === path + '/artifacts/' + kind, 'cam_artifact_path');
    const response = await request('/api/cam' + item.download.url, { headers: header });
    const bytes = await response.arrayBuffer();
    check(item.size_bytes === bytes.byteLength && item.sha256 === await hash(bytes) &&
      response.headers.get('Content-Type') === item.mime_type, 'cam_artifact_integrity');
    artifacts[kind] = { bytes, sha256: item.sha256, mime: item.mime_type };
  }
  return { camJob: task.job.job_id, job: artifacts.job };
}

async function runDevice(config, token, fileURL) {
  stage = 'claim';
  const post = async (route, payload) => (await request('/api/iot/v1/' + route, {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(payload),
  })).json();
  const secret = () => btoa(String.fromCharCode(...crypto.getRandomValues(new Uint8Array(32))))
    .replaceAll('+', '-').replaceAll('/', '_').replaceAll('=', '');
  const device = config.device_id;
  const claim = await post('device-claims', { token, device_id: device, claim_token: config.claim_token,
    app_id: 'claim-' + random(), app_secret: secret() });
  check(claim.claim_state === 'ready', 'claim_state');
  const list = await post('device-list', { token });
  check(list.devices.some(item => item.device_id === device && item.claim_state === 'ready'), 'device_list_claim');
  stage = 'enroll';
  const app = 'browser-' + random(), appSecret = secret();
  const enrollment = await post('device-app-enrollments', { token, device_id: device, app_id: app, app_secret: appSecret });
  check(enrollment.broker.subscribe_topic === 'app/' + app + '/recv', 'app_identity');
  stage = 'websocket_auth';
  const ws = new WebSocket('ws://' + location.host + '/api/iot/v1/frames/ws');
  const frames = [];
  const phases = [];
  const runtimeID = () => frames.find(frame => frame.payload?.method === 'device.job.state')?.payload.params.runtime_id;
  ws.onmessage = ({ data }) => frames.push(JSON.parse(data));
  ws.onopen = () => ws.send(JSON.stringify({ type: 'authenticate', token, app_id: app, app_secret: appSecret }));
  let id = 0;
  const matchingEvent = (frame, method, predicate) => frame.kind === 'event' && frame.target?.id === app &&
    frame.source?.id === device && frame.payload?.method === method &&
    frame.payload.params?.simulated === true && predicate(frame.payload.params);
  async function wait(predicate, timeout = 10000) {
    const deadline = Date.now() + timeout;
    while (Date.now() < deadline) {
      const event = frames.find(predicate);
      if (event) return event;
      check(ws.readyState < WebSocket.CLOSING, stage + '_closed');
      await sleep(50);
    }
    throw new Error(stage + '_timeout');
  }
  async function command(method, params) {
    const requestID = ++id;
    ws.send(JSON.stringify({ kind: 'req', request_id: requestID, source: { role: 'client', id: app },
      target: { role: 'device', id: device }, payload: { request_id: requestID, method, params } }));
    const response = await wait(frame => frame.request_id === requestID && (frame.kind === 'resp' || frame.type === 'transport_error'));
    check(response.payload?.ok && response.source?.id === device && response.target?.id === app, stage + '_rejected');
    return response.payload.ok;
  }
  try {
    await wait(frame => frame.type === 'ready' && frame.app_id === app && Date.parse(frame.expires_at) > Date.now());
    stage = 'runtime_status';
    await command('device.device.get_status', {});
    await wait(frame => matchingEvent(frame, 'device.job.state', job => job.phase === 'empty'));
    await wait(frame => matchingEvent(frame, 'device.jog.position', position => position.runtime_id === runtimeID()));
    const runtime = runtimeID();
    let sequence = -1;
    const phase = async (name, jobID, timeout) => {
      stage = 'runtime_' + name;
      const event = await wait(frame => matchingEvent(frame, 'device.job.state', job => job.phase === name &&
        job.job_id === jobID && job.runtime_id === runtime && job.device_seq > sequence), timeout);
      sequence = event.payload.params.device_seq;
      phases.push([name, sequence]);
      return event.payload.params;
    };
    stage = 'runtime_download';
    const downloaded = await command('device.job.download', { file_url: fileURL });
    check(downloaded.accepted === 'download' && downloaded.job_id, 'job_acceptance_identity');
    const jobID = downloaded.job_id;
    await phase('downloaded', jobID);
    stage = 'runtime_load';
    await command('device.job.load', { job_id: jobID });
    await phase('loaded', jobID);
    stage = 'runtime_home';
    await command('device.device.home', {});
    await wait(frame => matchingEvent(frame, 'device.jog.position', position =>
      position.runtime_id === runtime && position.homing === 'homed' && position.device_seq > sequence));
    // This page is launched only by an explicit --chrome smoke run on a disposable simulator.
    stage = 'runtime_start';
    await command('device.job.start', { job_id: jobID });
    await phase('running', jobID);
    const finished = await phase('finished', jobID, 50000);
    check(finished.progress.percent === 100, 'terminal_progress');
    return { runtime_id: runtime, job_id: jobID, phases, percent: finished.progress.percent };
  } finally {
    ws.close();
  }
}

async function main() {
  const config = await (await request('/__setup')).json();
  stage = 'user_login';
  const token = await signIn();
  const authorization = 'Bearer ' + token;
  const { camJob, job } = await camRun(authorization);
  const call = async (action, payload) => (await request('/api/iot/v1/files/' + action, {
    method: 'POST', headers: { 'Content-Type': 'application/json', Authorization: authorization },
    body: JSON.stringify(payload),
  })).json();
  stage = 'iot_upload_ticket';
  const put = await call('uploads', { content_type: job.mime });
  check(put.method === 'PUT' && new URL(put.url).origin === config.storage_origin, 'signed_put_origin');
  stage = 'signed_put';
  const upload = await fetch(put.url, { method: put.method, headers: put.headers, body: job.bytes, redirect: 'error' });
  check(upload.ok, 'signed_put_http_' + upload.status);
  stage = 'iot_download_ticket';
  const get = await call('downloads', { object_key: put.object_key });
  check(get.method === 'GET' && new URL(get.url).origin === config.storage_origin, 'signed_get_origin');
  stage = 'signed_get';
  const response = await request(get.url);
  const bytes = await response.arrayBuffer();
  check(bytes.byteLength === job.bytes.byteLength && await hash(bytes) === job.sha256 &&
    response.headers.get('Content-Type') === job.mime, 'signed_get_integrity');
  const receipt = await runDevice(config, token, get.url);
  return { ok: true, cam_job_id: camJob, artifact_sha256: job.sha256, size_bytes: bytes.byteLength, ...receipt };
}

let result;
try {
  result = await main();
} catch (error) {
  const reason = /^[a-z0-9_]+$/.test(error.message) ? error.message : 'unexpected_error';
  result = { ok: false, stage, reason };
}
await fetch('/__result', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(result) });
