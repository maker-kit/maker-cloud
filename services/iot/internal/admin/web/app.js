(() => {
  "use strict";

  const $ = (selector) => document.querySelector(selector);
  const appearanceKey = "cavo-cloud-admin-appearance-v1";
  const validThemes = new Set(["light", "dark"]);
  const paletteIDs = [
    "laser",
    "gradient",
    "lavender",
    "tiffany",
    "orange",
    "apricot",
    "yellow",
    "cabernet",
    "glacier",
    "blue",
    "teal",
    "green",
    "coral",
  ];
  const validPalettes = new Set(paletteIDs);
  const paletteFills = new Map([
    ["laser", "linear-gradient(90deg, #6C8CFF 0%, #B18CFF 100%)"],
    ["gradient", "linear-gradient(90deg, #6C8CFF 0%, #B18CFF 55%, #FB7185 100%)"],
  ]);

  const state = {
    view: "bindings",
    query: "",
    offset: 0,
    limit: 25,
    claimState: "",
    presence: "",
    provisioningState: "",
    page: null,
    controller: null,
    focusOrigin: null,
  };

  const views = {
    users: {
      title: "用户",
      description: "查看 User 服务公开提供的账号资料。",
      endpoint: "./api/users",
      placeholder: "搜索账号、显示名称或用户 ID",
    },
    devices: {
      title: "设备",
      description: "查看真实 onboarding 设备、认领与在线状态。",
      endpoint: "./api/onboarding/devices",
      placeholder: "搜索设备名称、设备 ID、用户或 App ID",
    },
    bindings: {
      title: "绑定关系",
      description: "查看 JWT claim 建立的真实用户设备关系。",
      endpoint: "./api/onboarding/bindings",
      placeholder: "搜索用户、设备名称或 ID",
    },
  };

  class RequestError extends Error {
    constructor(message, status) {
      super(message);
      this.status = status;
    }
  }

  function element(tag, value = "", className = "") {
    const node = document.createElement(tag);
    node.textContent = value;
    if (className) node.className = className;
    return node;
  }

  function cell(content) {
    const node = document.createElement("td");
    if (content instanceof Node) node.append(content);
    else node.textContent = content ?? "未提供";
    return node;
  }

  function entity(name, id, kind, onOpen) {
    const wrap = element("div", "", "entity");
    const avatar = element("span", kind === "user" ? initial(name) : "◇", "avatar");
    const content = document.createElement("div");
    const button = element("button", name, "entity-link");
    button.type = "button";
    button.addEventListener("click", (event) => onOpen(event.currentTarget));
    content.append(button);
    if (id) content.append(element("small", id, "mono muted"));
    wrap.append(avatar, content);
    return wrap;
  }

  function initial(value) {
    return Array.from(value || "?")[0] || "?";
  }

  function formatTime(value) {
    if (!value) return "未提供";
    const date = new Date(value);
    if (Number.isNaN(date.getTime())) return "未提供";
    return new Intl.DateTimeFormat("zh-CN", {
      dateStyle: "medium",
      timeStyle: "short",
    }).format(date);
  }

  function claimLabel(value) {
    return {
      unclaimed: "未绑定",
      pending: "绑定待完成",
      ready: "已绑定",
    }[value] || "状态未知";
  }

  function provisioningLabel(value) {
    return {
      pending: "开通中",
      ready: "已就绪",
      failed: "开通失败",
    }[value] || "状态未知";
  }

  function presenceLabel(value) {
    return { online: "在线", offline: "离线" }[value] || "未知";
  }

  function pill(value, label) {
    return element("span", label, `pill ${value || "unknown"}`);
  }

  function presence(value) {
    return element("span", presenceLabel(value), `presence ${value || "unknown"}`);
  }

  function normalizePalette(value) {
    const migrated = value === "pine" ? "green" : value;
    return validPalettes.has(migrated) ? migrated : null;
  }

  function readAppearance() {
    const appearance = {
      theme: "light",
      palette: "laser",
      colors: { light: "laser", dark: "laser" },
    };
    try {
      const saved = JSON.parse(localStorage.getItem(appearanceKey));
      if (validThemes.has(saved?.theme)) appearance.theme = saved.theme;
      const legacyPalette = normalizePalette(saved?.palette);
      for (const mode of validThemes) {
        appearance.colors[mode] = normalizePalette(saved?.colors?.[mode]) || legacyPalette || "laser";
      }
      appearance.palette = appearance.colors[appearance.theme];
    } catch (_) {
      // Storage is optional; the admin data never enters localStorage.
    }
    return appearance;
  }

  function applyAppearance(appearance, save = false) {
    document.body.dataset.theme = appearance.theme;
    document.body.dataset.palette = appearance.palette;
    document.body.style.setProperty("--action-fill", paletteFills.get(appearance.palette) || "var(--button)");
    $("#theme").value = appearance.theme;
    $("#palette").value = appearance.palette;
    if (!save) return;
    try {
      localStorage.setItem(appearanceKey, JSON.stringify(appearance));
      $("#appearance-note").textContent = "已分别记住浅色与深色的主题选择。";
    } catch (_) {
      $("#appearance-note").textContent = "浏览器未允许保存，本次页面仍可使用。";
    }
  }

  async function requestJSON(path, options = {}) {
    const response = await fetch(path, {
      ...options,
      headers: { Accept: "application/json", ...(options.headers || {}) },
    });
    if (response.ok) return response.json();
    let message = `请求失败（HTTP ${response.status}）`;
    try {
      const body = await response.json();
      message = body.error?.message || message;
    } catch (_) {
      // Preserve the HTTP status fallback for non-JSON failures.
    }
    throw new RequestError(message, response.status);
  }

  function pageURL() {
    const config = views[state.view];
    const url = new URL(config.endpoint, window.location.href);
    url.searchParams.set("offset", String(state.offset));
    url.searchParams.set("limit", String(state.limit));
    if (state.query) url.searchParams.set("q", state.query);
    if (state.view === "devices") {
      if (state.claimState) url.searchParams.set("claim_state", state.claimState);
      if (state.presence) url.searchParams.set("presence", state.presence);
      if (state.provisioningState) url.searchParams.set("provisioning_state", state.provisioningState);
    }
    if (state.view === "bindings" && state.claimState) {
      url.searchParams.set("claim_state", state.claimState);
    }
    return url;
  }

  async function loadPage() {
    state.controller?.abort();
    const controller = new AbortController();
    state.controller = controller;
    renderState("loading");
    $("#refresh").disabled = true;
    try {
      const page = await requestJSON(pageURL(), { signal: controller.signal });
      if (controller !== state.controller) return;
      if (state.offset > 0 && page.items.length === 0) {
        state.offset = Math.max(0, state.offset - state.limit);
        await loadPage();
        return;
      }
      state.page = page;
      renderPage();
    } catch (error) {
      if (error.name !== "AbortError" && controller === state.controller) {
        renderState("error", error.message);
      }
    } finally {
      if (controller === state.controller) $("#refresh").disabled = false;
    }
  }

  function renderState(kind, message = "") {
    $("#data-table").hidden = true;
    $("#list-state").hidden = false;
    $("#result-count").textContent = "";
    $("#range-label").textContent = "";
    $("#previous").disabled = true;
    $("#next").disabled = true;
    $("#page-size").disabled = kind === "loading";
    const group = document.createElement("div");
    if (kind === "loading") {
      group.append(
        element("span", "V", "loading-mark"),
        element("h2", `正在加载${views[state.view].title}`),
        element("p", "正在读取真实服务数据，请稍候。"),
      );
    } else if (kind === "error") {
      group.append(
        element("span", "!", "state-icon"),
        element("h2", `暂时无法读取${views[state.view].title}`),
        element("p", message || "查询失败，请重试。原有筛选条件会保留。"),
      );
      const retry = element("button", "重试");
      retry.type = "button";
      retry.addEventListener("click", loadPage);
      group.append(retry);
    } else {
      group.append(
        element("span", "—", "state-icon"),
        element("h2", hasFilters() ? "没有匹配结果" : `暂无${views[state.view].title}`),
        element("p", hasFilters() ? "调整关键词或筛选条件后再试。" : "服务已连接，当前没有记录。"),
      );
      if (hasFilters()) {
        const clear = element("button", "清除筛选");
        clear.type = "button";
        clear.addEventListener("click", clearFilters);
        group.append(clear);
      }
    }
    $("#list-state").replaceChildren(group);
  }

  function renderPage() {
    const items = state.page?.items || [];
    if (!items.length) {
      renderState("empty");
      $("#page-label").textContent = "第 1 页";
      return;
    }

    $("#list-state").hidden = true;
    $("#data-table").hidden = false;
    renderHead();
    $("#table-body").replaceChildren(...items.map(renderRow));

    const start = state.page.offset + 1;
    const end = state.page.offset + items.length;
    $("#result-count").textContent = `本页 ${items.length} 条${state.page.has_more ? " · 还有更多" : ""}`;
    $("#range-label").textContent = `${start}–${end} 条`;
    $("#page-label").textContent = `第 ${Math.floor(state.page.offset / state.page.limit) + 1} 页`;
    $("#previous").disabled = state.page.offset === 0;
    $("#next").disabled = !state.page.has_more;
    $("#page-size").disabled = false;
  }

  function renderHead() {
    const labels = {
      users: ["用户", "账号名称", "用户 ID", ""],
      devices: ["设备", "所属用户", "绑定状态", "在线状态", "最近在线", ""],
      bindings: ["用户", "设备", "绑定状态", "在线状态", "绑定时间", ""],
    }[state.view];
    $("#table-head").replaceChildren(...labels.map((label) => {
      const node = element("th", label);
      node.scope = "col";
      if (!label) node.append(element("span", "查看详情", "sr-only"));
      return node;
    }));
  }

  function renderRow(record) {
    const row = document.createElement("tr");
    const open = (trigger) => showDetail(record, trigger);
    if (state.view === "users") {
      const label = record.display_name || record.name || "未命名用户";
      row.append(
        cell(entity(label, "", "user", open)),
        cell(element("span", record.name || "未提供", "copyable")),
        cell(element("span", record.user_id, "mono")),
      );
    } else if (state.view === "devices") {
      row.append(
        cell(entity(record.device_name || "未命名设备", record.device_id, "device", open)),
        cell(record.owner_user_id ? element("span", record.owner_user_id, "mono") : element("span", "尚未绑定", "muted")),
        cell(pill(record.claim_state, claimLabel(record.claim_state))),
        cell(presence(record.presence)),
        cell(record.last_seen ? element("time", formatTime(record.last_seen)) : element("span", "未提供", "muted")),
      );
    } else {
      row.append(
        cell(entity(record.user_id, "", "user", open)),
        cell(entity(record.device_name || "未命名设备", record.device_id, "device", open)),
        cell(pill(record.claim_state, claimLabel(record.claim_state))),
        cell(presence(record.presence)),
        cell(element("span", "未提供", "muted")),
      );
    }
    const action = element("button", "→", "row-action");
    action.type = "button";
    action.setAttribute("aria-label", `查看 ${record.device_name || record.display_name || record.user_id} 详情`);
    action.setAttribute("aria-haspopup", "dialog");
    action.addEventListener("click", (event) => open(event.currentTarget));
    row.append(cell(action));
    return row;
  }

  function hasFilters() {
    return Boolean(state.query || state.claimState || state.presence || state.provisioningState);
  }

  function clearFilters() {
    state.query = "";
    state.claimState = "";
    state.presence = "";
    state.provisioningState = "";
    state.offset = 0;
    $("#search").value = "";
    $("#clear-search").hidden = true;
    $("#claim-filter").value = "";
    $("#presence-filter").value = "";
    $("#provisioning-filter").value = "";
    loadPage();
  }

  function configureView() {
    const config = views[state.view];
    $("#page-title").textContent = config.title;
    $("#page-description").textContent = config.description;
    $("#table-caption").textContent = `${config.title}列表`;
    $("#search").placeholder = config.placeholder;
    $("#claim-filter-label").hidden = state.view === "users";
    $("#presence-filter-label").hidden = state.view !== "devices";
    $("#provisioning-filter-label").hidden = state.view !== "devices";
    const claimOptions = state.view === "devices"
      ? [["", "全部状态"], ["unclaimed", "未绑定"], ["pending", "绑定待完成"], ["ready", "已绑定"]]
      : [["", "全部状态"], ["pending", "绑定待完成"], ["ready", "已绑定"]];
    $("#claim-filter").replaceChildren(...claimOptions.map(([value, label]) => {
      const option = element("option", label);
      option.value = value;
      return option;
    }));
    $("#claim-filter").value = state.claimState;
    $("#presence-filter").value = state.presence;
    $("#provisioning-filter").value = state.provisioningState;
    document.querySelectorAll("[data-view]").forEach((button) => {
      if (button.dataset.view === state.view) button.setAttribute("aria-current", "page");
      else button.removeAttribute("aria-current");
    });
  }

  function navigate(view, query = "") {
    if (!views[view]) return;
    state.view = view;
    state.query = query;
    state.offset = 0;
    state.claimState = "";
    state.presence = "";
    state.provisioningState = "";
    $("#search").value = query;
    $("#clear-search").hidden = !query;
    configureView();
    $("#list-scroll").scrollTop = 0;
    loadPage();
  }

  function detailIdentity(name, id, kind) {
    const section = element("section", "", "detail-identity");
    section.append(
      element("span", kind === "user" ? initial(name) : "◇", "avatar"),
      element("strong", name),
      element("p", id, "mono muted"),
    );
    return section;
  }

  function fields(items) {
    const list = document.createElement("dl");
    items.forEach(([label, value, mono = false]) => {
      list.append(element("dt", label), element("dd", value || "未提供", mono ? "mono" : ""));
    });
    return list;
  }

  async function showDetail(record, trigger) {
    state.focusOrigin = trigger;
    const dialog = $("#detail");
    const body = $("#detail-content");
    $("#detail-title").textContent = `${views[state.view].title}详情`;
    body.replaceChildren(element("div", "正在读取详情…", "state muted"));
    dialog.showModal();
    $("#detail-close").focus();

    try {
      if (state.view === "users") {
        const user = await requestJSON(`./api/users/${encodeURIComponent(record.user_id)}`);
        renderUserDetail(user);
      } else if (state.view === "devices") {
        const device = await requestJSON(`./api/onboarding/devices/${encodeURIComponent(record.device_id)}`);
        renderDeviceDetail(device);
      } else {
        const binding = await requestJSON(`./api/onboarding/bindings/${encodeURIComponent(record.device_id)}`);
        let user = null;
        try {
          user = await requestJSON(`./api/users/${encodeURIComponent(binding.user_id)}`);
        } catch (_) {
          // The binding is authoritative even when public user data is unavailable.
        }
        renderBindingDetail(binding, user);
      }
    } catch (error) {
      body.replaceChildren(
        element("span", "!", "state-icon"),
        element("h3", "无法读取详情", "detail-section"),
        element("p", error.message, "detail-note"),
      );
    }
  }

  function renderUserDetail(user) {
    const name = user.display_name || user.name || "未命名用户";
    const body = $("#detail-content");
    body.replaceChildren(
      detailIdentity(name, user.user_id, "user"),
      fields([
        ["显示名称", user.display_name],
        ["账号名称", user.name],
        ["用户 ID", user.user_id, true],
      ]),
    );
    const link = element("button", "查看绑定关系 →", "detail-link");
    link.type = "button";
    link.addEventListener("click", () => {
      closeDetail();
      navigate("bindings", user.user_id);
    });
    body.append(link);
  }

  function renderDeviceDetail(device) {
    const body = $("#detail-content");
    body.replaceChildren(
      detailIdentity(device.device_name || "未命名设备", device.device_id, "device"),
      element("h3", "身份与归属", "detail-section"),
      fields([
        ["设备 ID", device.device_id, true],
        ["设备名称", device.device_name],
        ["用户 ID", device.owner_user_id || "尚未绑定", true],
        ["App ID", device.app_id, true],
        ["开通状态", provisioningLabel(device.provisioning_state)],
        ["绑定状态", claimLabel(device.claim_state)],
      ]),
      element("h3", "连接状态", "detail-section"),
      fields([
        ["设备在线", presenceLabel(device.presence)],
        ["最近在线", formatTime(device.last_seen)],
        ["创建时间", formatTime(device.created_at)],
        ["更新时间", formatTime(device.updated_at)],
      ]),
      element("p", "在线状态来自 presence；设备离线不会解除用户绑定。", "detail-note"),
    );
  }

  function renderBindingDetail(binding, user) {
    const userName = user?.display_name || user?.name || "用户资料暂缺";
    const body = $("#detail-content");
    body.replaceChildren(
      detailIdentity(binding.device_name || "未命名设备", binding.device_id, "device"),
      element("h3", "用户与设备关系", "detail-section"),
      fields([
        ["用户名称", userName],
        ["用户 ID", binding.user_id, true],
        ["设备名称", binding.device_name],
        ["设备 ID", binding.device_id, true],
        ["App ID", binding.app_id, true],
        ["绑定状态", claimLabel(binding.claim_state)],
        ["绑定时间", "未提供"],
      ]),
      element("h3", "连接状态", "detail-section"),
      fields([
        ["设备在线", presenceLabel(binding.presence)],
        ["最近在线", formatTime(binding.last_seen)],
      ]),
      element("p", "当前存储没有可靠的绑定时间，因此没有用设备创建、更新或 grant 时间代替。", "detail-note"),
    );
    if (!user) {
      body.append(element("p", "用户资料暂时无法读取；绑定关系仍按原 user_id 完整保留。", "detail-note"));
    }
  }

  function closeDetail() {
    $("#detail").close();
  }

  document.querySelectorAll("[data-view]").forEach((button) => {
    button.addEventListener("click", () => navigate(button.dataset.view));
  });

  $("#search-form").addEventListener("submit", (event) => {
    event.preventDefault();
    state.query = $("#search").value.trim();
    state.offset = 0;
    $("#clear-search").hidden = !state.query;
    loadPage();
  });

  $("#search").addEventListener("input", () => {
    $("#clear-search").hidden = !$("#search").value;
  });

  $("#clear-search").addEventListener("click", () => {
    state.query = "";
    state.offset = 0;
    $("#search").value = "";
    $("#clear-search").hidden = true;
    loadPage();
    $("#search").focus();
  });

  $("#claim-filter").addEventListener("change", (event) => {
    state.claimState = event.target.value;
    state.offset = 0;
    loadPage();
  });
  $("#presence-filter").addEventListener("change", (event) => {
    state.presence = event.target.value;
    state.offset = 0;
    loadPage();
  });
  $("#provisioning-filter").addEventListener("change", (event) => {
    state.provisioningState = event.target.value;
    state.offset = 0;
    loadPage();
  });
  $("#page-size").addEventListener("change", (event) => {
    state.limit = Number(event.target.value);
    state.offset = 0;
    loadPage();
  });
  $("#previous").addEventListener("click", () => {
    state.offset = Math.max(0, state.offset - state.limit);
    $("#list-scroll").scrollTop = 0;
    loadPage();
  });
  $("#next").addEventListener("click", () => {
    if (!state.page?.has_more) return;
    state.offset = state.page.next_offset;
    $("#list-scroll").scrollTop = 0;
    loadPage();
  });
  $("#refresh").addEventListener("click", loadPage);
  $("#detail-close").addEventListener("click", closeDetail);
  $("#detail").addEventListener("close", () => {
    if (state.focusOrigin?.isConnected) state.focusOrigin.focus();
  });
  $("#detail").addEventListener("click", (event) => {
    if (event.target !== $("#detail")) return;
    const bounds = $("#detail").getBoundingClientRect();
    if (event.clientX < bounds.left) closeDetail();
  });

  const appearance = readAppearance();
  applyAppearance(appearance);
  $("#theme").addEventListener("change", (event) => {
    appearance.theme = event.target.value;
    appearance.palette = appearance.colors[appearance.theme];
    applyAppearance(appearance, true);
  });
  $("#palette").addEventListener("change", (event) => {
    appearance.palette = event.target.value;
    appearance.colors[appearance.theme] = appearance.palette;
    applyAppearance(appearance, true);
  });

  configureView();
  loadPage();
})();
