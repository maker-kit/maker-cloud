import { createHash, randomBytes } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { setTimeout as delay } from 'node:timers/promises';
import { AssetService } from '../../desktop-studio/electron/services/cloud/assets.mjs';
import { HttpClient, McpClient } from '../../desktop-studio/electron/services/cloud/http.mjs';
import { NativeDeviceTransport } from '../../desktop-studio/electron/services/device/transport.mjs';
import { NativeRuntime } from '../../desktop-studio/electron/services/native-runtime.mjs';

let stage = 'configuration';
const check = (condition, code) => { if (!condition) throw new Error(code); };
const sha = bytes => 'sha256:' + createHash('sha256').update(bytes).digest('hex');
const random = () => randomBytes(16).toString('hex');
const signal = AbortSignal.timeout(95000);

async function wait(find, timeout = 12000) {
  const end = Date.now() + timeout;
  while (Date.now() < end) {
    const result = find();
    if (result) return result;
    await delay(25, undefined, { signal });
  }
  throw new Error('timeout');
}

async function login(origin, http) {
  const mcp = new McpClient(origin + '/mcp', http);
  try {
    const identity = { name: 'desktop-lab-' + random().slice(0, 16), password: random() };
    await mcp.call('account.register', identity, signal);
    const session = await mcp.call('account.login', identity, signal);
    check(session.token && session.user_id, 'invalid_user_session');
    return session.token;
  } finally {
    if (mcp.session) await fetch(mcp.url, { method: 'DELETE', headers: { 'Mcp-Session-Id': mcp.session }, signal });
  }
}

async function engraving(origin, token, http) {
  const cases = JSON.parse(readFileSync(new URL('./fixtures/studio-cam/cases.json', import.meta.url)));
  const fixture = cases.tabletop;
  const model = readFileSync(new URL('./fixtures/studio-cam/' + fixture.archive, import.meta.url));
  check(sha(model) === fixture.archive_sha256, 'archive_hash');
  const headers = { Authorization: 'Bearer ' + token };
  const { value: uploaded } = await http.request(origin + '/v1/cam/archives', { body: model, signal,
    headers: { ...headers, 'Content-Type': 'application/vnd.cavo.project+zip' } });
  const { value: task } = await http.request(origin + '/v1/cam/jobs', { headers, signal, body: {
    schema_version: 1, idempotency_key: random(), archive: uploaded.archive, source: fixture.source, sdk_version: '0.1.0',
    cam_request: { schemaVersion: 1, sourceRevision: fixture.source.revision, ...fixture.scope, toleranceMm: 0.05,
      machineProfile: { id: 'cavo-virtual-c-v1', version: '1' } },
  } });
  const taskPath = '/v1/cam/jobs/' + task.job.job_id;
  for (let attempt = 0; attempt < 100; attempt++) {
    const { value: job } = await http.request(origin + taskPath, { method: 'GET', headers, signal });
    if (['queued', 'running'].includes(job.status)) {
      await delay(150, undefined, { signal });
      continue;
    }
    check(job.status === 'succeeded' && job.imported_source.head_token === fixture.source.head_token, 'surface_cam_failed');
    const item = job.artifacts.find(a => a.kind === 'job');
    check(item?.physical_machine === false && item.download.method === 'GET' &&
      item.download.url === taskPath + '/artifacts/job', 'surface_artifact_invalid');
    const result = await http.request(origin + item.download.url, { method: 'GET', headers, signal, raw: true });
    check(sha(result.value) === item.sha256 && result.value.length === item.size_bytes &&
      result.headers.get('content-type') === item.mime_type, 'surface_artifact_mismatch');
    return { bytes: result.value, digest: item.sha256, mime: item.mime_type };
  }
  throw new Error('surface_cam_timeout');
}

async function storage(config, token, job) {
  const evidence = {};
  const http = new HttpClient(async (input, options) => {
    const url = new URL(input);
    if (url.origin === config.iot) {
      stage = url.pathname.endsWith('/uploads') ? 'upload_ticket' : 'download_ticket';
    } else {
      stage = options.method === 'PUT' ? 'object_put' : 'object_get';
      check(url.origin === config.storage_origin && !new Headers(options.headers).has('authorization'), 'object_origin_or_auth');
    }
    const response = await fetch(input, options);
    evidence[stage] = response.status;
    return response;
  });
  const assets = new AssetService({ config: { assetOrigin: config.iot }, http, token: () => token });
  const artifact = await assets.upload(job.bytes, job.mime, { signal });
  check('sha256:' + artifact.sha256 === job.digest, 'uploaded_hash');
  const ticket = await assets.downloadTicket(artifact, signal);
  const bytes = await assets.readSignedDownload(artifact, ticket, signal);
  check(sha(bytes) === job.digest, 'downloaded_hash');
  return { ticket, evidence };
}

async function runDevice(config, token, ticket, job, http) {
  const { device_id: device } = config;
  const app = 'desktop-' + random();
  const secret = randomBytes(32).toString('base64url');
  const claim = async (path, body) => (await http.request(config.iot + '/v1/' + path, {
    signal, body: { ...body, token, device_id: device, app_id: app, app_secret: secret },
  })).value;
  stage = 'claim';
  const claimed = await claim('device-claims', { claim_token: config.claim_token });
  check(claimed.device_id === device && claimed.claim_state === 'ready', 'device_claim_failed');
  stage = 'enroll';
  const enrolled = await claim('device-app-enrollments', {});
  check(enrolled.broker?.endpoint === 'mqtt://studio-lab-broker:1883' &&
    enrolled.broker.username === 'app:' + app && enrolled.broker.publish_topic === 'app/' + app + '/send' &&
    enrolled.broker.subscribe_topic === 'app/' + app + '/recv', 'invalid_mqtt_enrollment');
  stage = 'mqtt_connect';
  const frames = [];
  let failed = false;
  const transport = new NativeDeviceTransport(new NativeRuntime(), value => frames.push(value), () => { failed = true; });
  function find(predicate) {
    check(!failed, 'mqtt_disconnected');
    return frames.find(predicate);
  }
  async function command(method, params = {}, expectedRejection) {
    const id = transport.send(method, params);
    const response = await wait(() => find(frame => frame.request_id === id &&
      ['response', 'failed'].includes(frame.type)));
    check(response.type === 'response', 'mqtt_request_failed');
    if (expectedRejection) {
      check(response.response?.err?.message === expectedRejection, 'unexpected_device_rejection');
      return;
    }
    check(response.response?.ok, 'device_rejected');
    return response.response.ok;
  }
  const event = (method, predicate, timeout) => wait(() => find(frame =>
    frame.type === 'event' && frame.method === method && frame.params?.simulated === true && predicate(frame.params))?.params, timeout);
  try {
    // The device uses Docker DNS. Electron uses the same broker's loopback port mapping.
    transport.connect({ deviceId: device, config: { app_id: app, broker: {
      host: '127.0.0.1', port: config.broker_port, tls: false, password: secret, connect_timeout_ms: 5000,
    } } });
    stage = 'mqtt_initial_state';
    await command('device.device.get_status');
    const initial = await event('device.job.state', value => value.phase === 'empty');
    const runtime = initial.runtime_id;
    const initialPosition = await event('device.jog.position', value => value.runtime_id === runtime);
    check(/^boot-[a-z0-9-]+$/.test(runtime) && initialPosition.homing !== 'homed', 'unexpected_initial_runtime');
    let sequence = initial.device_seq;
    const receipts = {};
    const record = (phase, value) => {
      check(Number.isSafeInteger(value.device_seq) && value.device_seq > sequence, 'non_monotonic_receipt');
      sequence = value.device_seq;
      receipts[phase] = sequence;
    };
    stage = 'mqtt_download_acceptance';
    const accepted = await command('device.job.download', { file_url: ticket.url });
    check(accepted.accepted === 'download' && new RegExp('^' + runtime + '-job-[0-9]+$').test(accepted.job_id), 'device_job_id');
    const jobID = accepted.job_id;
    async function phase(wanted, timeout) {
      stage = 'device_' + wanted;
      const value = await event('device.job.state', state => state.runtime_id === runtime &&
        state.job_id === jobID && state.device_seq > sequence && [wanted, 'failed', 'cancelled'].includes(state.phase), timeout);
      check(value.phase === wanted, 'device_reported_' + value.phase);
      record(wanted, value);
      return value;
    }
    const downloaded = await phase('downloaded');
    check(downloaded.progress?.bytes_received === job.bytes.length, 'device_download_size');
    stage = 'mqtt_load_acceptance';
    await command('device.job.load', { job_id: jobID });
    const loaded = await phase('loaded');
    check(loaded.readiness?.reason === 'home_required' && loaded.readiness.ready_seq === null, 'device_not_waiting_for_home');
    const identity = { runtime_id: runtime, job_id: jobID };
    stage = 'device_start_guard';
    await command('device.job.start', { job_id: jobID }, 'start_guard_required');
    await command('device.job.start', { ...identity, ready_seq: '0' }, 'home_required');
    stage = 'mqtt_home_acceptance';
    await command('device.device.home');
    stage = 'device_homed';
    record('homed', await event('device.jog.position', value => value.runtime_id === runtime &&
      value.device_seq > sequence && value.homing === 'homed'));
    const ready = await event('device.job.state', value => value.runtime_id === runtime && value.job_id === jobID &&
      value.phase === 'loaded' && value.device_seq >= sequence && value.readiness?.reason === null &&
      typeof value.readiness.ready_seq === 'string' && /^[1-9][0-9]*$/.test(value.readiness.ready_seq));
    stage = 'device_stale_start_guard';
    await command('device.job.start', { ...identity, ready_seq: '0' }, 'start_readiness_stale');
    stage = 'mqtt_start_acceptance';
    await command('device.job.start', { ...identity, ready_seq: ready.readiness.ready_seq });
    await phase('running');
    const finished = await phase('finished', 45000);
    check(finished.progress?.percent === 100, 'invalid_finished_progress');
    return { runtime_id: runtime, job_id: jobID, receipts, downloaded_bytes: downloaded.progress.bytes_received,
      rejected_starts: ['start_guard_required', 'home_required', 'start_readiness_stale'], percent: 100 };
  } finally {
    transport.close();
  }
}

try {
  const config = JSON.parse(readFileSync(0, 'utf8'));
  const http = new HttpClient();
  stage = 'user_login';
  const token = await login(config.user, http);
  stage = 'surface_cam';
  const job = await engraving(config.cam, token, http);
  const { ticket, evidence } = await storage(config, token, job);
  const receipt = await runDevice(config, token, ticket, job, http);
  console.log(JSON.stringify({ ok: true, storage_origin: config.storage_origin, http: evidence,
    artifact_sha256: job.digest, size_bytes: job.bytes.length, ...receipt }));
} catch (error) {
  // Service/SDK exception text may include a signed URL. Emit only allowlisted shapes.
  const status = /HTTP ([1-5][0-9]{2})/.exec(error.message)?.[1];
  const reason = status ? 'http_' + status : /^[a-z][a-z0-9_]{0,60}$/.test(error.message) ? error.message :
    error.code === 'timeout' || error.name === 'TimeoutError' ? 'timeout' : 'check_failed';
  console.log(JSON.stringify({ ok: false, stage, reason }));
  process.exitCode = 1;
}
