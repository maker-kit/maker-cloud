const $ = (selector) => document.querySelector(selector);

const state = { snapshot: null };

function textCell(value, className = "") {
  const cell = document.createElement("td");
  cell.textContent = value ?? "—";
  if (className) cell.className = className;
  return cell;
}

function emptyRow(columns, message) {
  const row = document.createElement("tr");
  const cell = textCell(message, "empty");
  cell.colSpan = columns;
  row.append(cell);
  return row;
}

function formatTime(seconds) {
  if (!seconds) return "—";
  return new Intl.DateTimeFormat("zh-CN", {
    dateStyle: "medium", timeStyle: "short"
  }).format(new Date(seconds * 1000));
}

function direction(value) {
  const span = document.createElement("span");
  span.className = value ? "yes" : "no";
  span.textContent = value ? "允许" : "禁止";
  return span;
}

function renderTable(selector, rows, columns, emptyMessage, makeRow) {
  const body = $(selector);
  body.replaceChildren();
  if (!rows.length) {
    body.append(emptyRow(columns, emptyMessage));
    return;
  }
  rows.forEach((item) => body.append(makeRow(item)));
}

function render(snapshot) {
  state.snapshot = snapshot;
  $("#owner-id").textContent = snapshot.owner_id;
  $("#identity-note").textContent = snapshot.identity_note;
  $("#device-count").textContent = String(snapshot.devices.length).padStart(2, "0");
  $("#app-count").textContent = String(snapshot.apps.length).padStart(2, "0");
  $("#grant-count").textContent = String(snapshot.grants.length).padStart(2, "0");

  const source = $("#user-source");
  source.className = `badge ${snapshot.user_source.status}`;
  const sourceLabels = { ready: "已连接", empty: "已连接 / 空", unavailable: "未连接" };
  source.textContent = sourceLabels[snapshot.user_source.status] || snapshot.user_source.status;
  $("#identity-note").textContent += ` ${snapshot.user_source.message}`;

  renderTable("#users-body", snapshot.users, 3, snapshot.user_source.message, (user) => {
    const row = document.createElement("tr");
    row.append(textCell(user.user_id), textCell(user.name), textCell(user.display_name || "—"));
    return row;
  });

  renderTable("#devices-body", snapshot.devices, 4, "demo-owner 当前没有设备。", (device) => {
    const row = document.createElement("tr");
    row.append(textCell(device.device_id), textCell(device.owner_id), textCell(device.status), textCell(formatTime(device.updated_at)));
    return row;
  });

  renderTable("#apps-body", snapshot.apps, 4, "demo-owner 当前没有 App。", (app) => {
    const row = document.createElement("tr");
    row.append(textCell(app.app_id), textCell(app.owner_id), textCell(app.status), textCell(formatTime(app.updated_at)));
    return row;
  });

  renderTable("#grants-body", snapshot.grants, 5, "当前没有 App ↔ 设备授权。", (grant) => {
    const row = document.createElement("tr");
    row.append(textCell(grant.app_id), textCell(grant.device_id));
    const appToDevice = document.createElement("td");
    appToDevice.append(direction(grant.app_to_device));
    const deviceToApp = document.createElement("td");
    deviceToApp.append(direction(grant.device_to_app));
    const actions = document.createElement("td");
    const revoke = document.createElement("button");
    revoke.type = "button";
    revoke.className = "danger";
    revoke.textContent = "撤销双向授权";
    revoke.addEventListener("click", () => revokeGrant(grant));
    actions.append(revoke);
    row.append(appToDevice, deviceToApp, actions);
    return row;
  });

  fillSelect('#put-grant select[name="app_id"]', snapshot.apps, "app_id", "没有可用 App");
  fillSelect('#put-grant select[name="device_id"]', snapshot.devices, "device_id", "没有已绑定设备");
}

function fillSelect(selector, items, key, emptyMessage) {
  const select = $(selector);
  const previous = select.value;
  select.replaceChildren();
  const placeholder = document.createElement("option");
  placeholder.value = "";
  placeholder.textContent = items.length ? "请选择" : emptyMessage;
  select.append(placeholder);
  items.forEach((item) => {
    const option = document.createElement("option");
    option.value = item[key];
    option.textContent = item[key];
    select.append(option);
  });
  if (items.some((item) => item[key] === previous)) select.value = previous;
}

async function request(path, options = {}) {
  const response = await fetch(path, {
    ...options,
    headers: options.body ? { "Content-Type": "application/json" } : undefined
  });
  if (response.ok) return response.status === 204 ? null : response.json();
  let message = `请求失败（HTTP ${response.status}）`;
  try {
    const body = await response.json();
    message = body.error?.message || message;
  } catch (_) {}
  throw new Error(message);
}

async function load() {
  const notice = $("#system-state");
  notice.className = "notice loading";
  notice.querySelector("strong").textContent = "正在读取真实服务数据";
  notice.querySelector("p").textContent = "不会填充示例数据。";
  $("#refresh").disabled = true;
  try {
    const snapshot = await request("./api/snapshot");
    render(snapshot);
    notice.className = "notice";
    notice.querySelector("strong").textContent = "IoT 服务已连接";
    notice.querySelector("p").textContent = `所有写入固定为 ${snapshot.owner_id}；账号身份映射尚未接通。`;
  } catch (error) {
    notice.className = "notice error";
    notice.querySelector("strong").textContent = "服务不可达";
    notice.querySelector("p").textContent = error.message;
  } finally {
    $("#refresh").disabled = false;
  }
}

let toastTimer;
function toast(message, isError = false) {
  const node = $("#action-status");
  node.textContent = message;
  node.className = `toast show${isError ? " error" : ""}`;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { node.className = "toast"; }, 4200);
}

async function withSubmit(form, action) {
  const button = form.querySelector('button[type="submit"]');
  button.disabled = true;
  try {
    await action();
    await load();
  } catch (error) {
    toast(error.message, true);
  } finally {
    button.disabled = false;
  }
}

$("#bind-device").addEventListener("submit", (event) => {
  event.preventDefault();
  const form = event.currentTarget;
  withSubmit(form, async () => {
    const deviceId = new FormData(form).get("device_id").trim();
    await request("./api/devices", { method: "POST", body: JSON.stringify({ device_id: deviceId }) });
    form.reset();
    toast(`设备 ${deviceId} 已绑定到 demo-owner。`);
  });
});

$("#put-grant").addEventListener("submit", (event) => {
  event.preventDefault();
  const form = event.currentTarget;
  withSubmit(form, async () => {
    const data = new FormData(form);
    const appId = data.get("app_id");
    const deviceId = data.get("device_id");
    const payload = {
      app_to_device: data.has("app_to_device"),
      device_to_app: data.has("device_to_app")
    };
    if (!payload.app_to_device && !payload.device_to_app) throw new Error("至少选择一个授权方向。");
    await request(`./api/grants/${encodeURIComponent(appId)}/${encodeURIComponent(deviceId)}`, {
      method: "PUT", body: JSON.stringify(payload)
    });
    toast(`${appId} ↔ ${deviceId} 的授权已保存。`);
  });
});

async function revokeGrant(grant) {
  const label = `${grant.app_id} ↔ ${grant.device_id}`;
  if (!window.confirm(`确认撤销 ${label} 的全部方向授权？`)) return;
  try {
    await request(`./api/grants/${encodeURIComponent(grant.app_id)}/${encodeURIComponent(grant.device_id)}`, { method: "DELETE" });
    toast(`${label} 的授权已撤销。`);
    await load();
  } catch (error) {
    toast(error.message, true);
  }
}

$("#refresh").addEventListener("click", load);
load();
