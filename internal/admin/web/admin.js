(() => {
    "use strict";

    const STORAGE_KEY = "kiro_admin_key";
    const THEME_KEY = "kiro_admin_theme";
    const REFRESH_INTERVAL = 30000; // 30s 自动刷新
    const PAGE_SIZE = 20;
    const BALANCE_BATCH_CONCURRENCY = 4;

    const state = {
        apiKey: "",
        credentials: [],
        selectedIDs: new Set(),
        currentID: 0,
        loadBalancingMode: "priority",
        balanceCache: new Map(), // id -> {data, ts}
        editingPriorityID: null,
        // 分页
        currentPage: 1,
        totalPages: 1,
        total: 0,
        available: 0,
        isLoadingPage: false,
        suspendedRecovery: null,
    };

    let refreshTimer = null;

    // ===================== Helpers =====================
    const $ = (sel) => document.querySelector(sel);
    const $$ = (sel) => [...document.querySelectorAll(sel)];

    function api(path, options = {}) {
        const opts = Object.assign({}, options);
        opts.headers = Object.assign(
            { "Content-Type": "application/json", "x-api-key": state.apiKey },
            options.headers || {}
        );
        if (opts.body && typeof opts.body !== "string") {
            opts.body = JSON.stringify(opts.body);
        }
        return fetch(path, opts).then(async (resp) => {
            const text = await resp.text();
            let data = null;
            if (text) {
                try { data = JSON.parse(text); } catch { /* 非 JSON */ }
            }
            if (!resp.ok) {
                const err = new Error((data && data.error && data.error.message) || `HTTP ${resp.status}`);
                err.status = resp.status;
                err.data = data;
                throw err;
            }
            return data;
        });
    }

    function toast(message, type = "info", duration = 3000) {
        const el = document.createElement("div");
        el.className = `toast ${type}`;
        el.textContent = message;
        $("#toast-container").appendChild(el);
        setTimeout(() => el.remove(), duration);
    }

    function formatRelative(rfc3339) {
        if (!rfc3339) return "-";
        const t = new Date(rfc3339).getTime();
        if (isNaN(t)) return rfc3339;
        const diff = Date.now() - t;
        const future = diff < 0;
        const abs = Math.abs(diff);
        const s = Math.floor(abs / 1000);
        if (s < 60) return future ? "即将" : `${s}秒前`;
        const m = Math.floor(s / 60);
        if (m < 60) return future ? `${m}分钟后` : `${m}分钟前`;
        const h = Math.floor(m / 60);
        if (h < 24) return future ? `${h}小时后` : `${h}小时前`;
        const d = Math.floor(h / 24);
        return future ? `${d}天后` : `${d}天前`;
    }

    function formatResetAt(unixSeconds) {
        if (!unixSeconds) return "-";
        const d = new Date(unixSeconds * 1000);
        if (isNaN(d.getTime())) return "-";
        return d.toLocaleDateString("zh-CN", { month: "short", day: "numeric" });
    }

    function escape(s) {
        if (s == null) return "";
        return String(s)
            .replace(/&/g, "&amp;")
            .replace(/</g, "&lt;")
            .replace(/>/g, "&gt;")
            .replace(/"/g, "&quot;");
    }

    function currentPageIDs() {
        return state.credentials.map((c) => c.id);
    }

    function syncSelectionToCurrentPage() {
        const visible = new Set(currentPageIDs());
        state.selectedIDs = new Set([...state.selectedIDs].filter((id) => visible.has(id)));
    }

    function selectedCredentials() {
        return state.credentials.filter((c) => state.selectedIDs.has(c.id));
    }

    async function runBatchRequests(ids, options) {
        if (!ids.length) {
            toast(options.emptyMessage || "没有可操作的凭据", "info");
            return;
        }
        if (options.confirmText && !confirm(options.confirmText(ids))) {
            return;
        }

        const trigger = options.trigger;
        if (trigger) trigger.disabled = true;
        try {
            const data = await api("/api/admin/credentials/bulk", {
                method: "POST",
                body: { action: options.action, ids },
            });
            const results = Array.isArray(data && data.results) ? data.results : [];
            let success = 0;
            const failed = [];

            for (const item of results) {
                if (item && item.success) {
                    success++;
                    if (typeof options.afterSuccess === "function") {
                        options.afterSuccess(item.id);
                    }
                    continue;
                }
                failed.push(`#${item && item.id ? item.id : "?"}: ${(item && item.message) || "未知错误"}`);
            }

            if (options.clearSelection) {
                state.selectedIDs.clear();
            }

            if (failed.length) {
                toast(`已完成 ${success} 个，失败 ${failed.length} 个`, "warning", 5000);
                console.warn((options.failureLogLabel || "批量操作失败") + ":", failed);
            } else {
                toast(options.successMessage ? options.successMessage(success) : `已完成 ${success} 个操作`, "success");
            }

            if (options.reloadPage !== false) {
                await loadPage(options.reloadPage || state.currentPage);
            } else {
                renderBulkBar();
            }
        } catch (err) {
            toast((options.requestErrorMessage || "批量操作失败：") + err.message, "error");
        } finally {
            if (trigger) trigger.disabled = false;
        }
    }

    // ===================== Theme =====================
    function applyTheme(theme) {
        document.body.classList.toggle("theme-dark", theme === "dark");
        document.body.classList.toggle("theme-light", theme === "light");
        localStorage.setItem(THEME_KEY, theme);
    }

    function initTheme() {
        const saved = localStorage.getItem(THEME_KEY);
        applyTheme(saved || "dark");
    }

    $("#theme-toggle").addEventListener("click", () => {
        const now = document.body.classList.contains("theme-dark") ? "light" : "dark";
        applyTheme(now);
    });

    // ===================== Login =====================
    function showLogin() {
        $("#login-view").classList.remove("hidden");
        $("#main-view").classList.add("hidden");
        state.selectedIDs.clear();
        if (refreshTimer) { clearInterval(refreshTimer); refreshTimer = null; }
    }

    function showMain() {
        $("#login-view").classList.add("hidden");
        $("#main-view").classList.remove("hidden");
        state.currentPage = 1;
        state.totalPages = 1;
        state.credentials = [];
        state.selectedIDs.clear();
        state.balanceCache.clear();
        loadPage(1);
        if (refreshTimer) clearInterval(refreshTimer);
        // 定时刷新：只重载当前页，不拉全部
        refreshTimer = setInterval(() => loadPage(state.currentPage, true), REFRESH_INTERVAL);
    }

    $("#login-form").addEventListener("submit", async (ev) => {
        ev.preventDefault();
        const key = $("#admin-key").value.trim();
        if (!key) return;
        state.apiKey = key;
        try {
            await api("/api/admin/credentials?page=1&pageSize=1");
            localStorage.setItem(STORAGE_KEY, key);
            $("#login-error").classList.add("hidden");
            showMain();
        } catch (err) {
            state.apiKey = "";
            $("#login-error").textContent = err.message || "登录失败";
            $("#login-error").classList.remove("hidden");
        }
    });

    $("#logout-btn").addEventListener("click", () => {
        state.apiKey = "";
        localStorage.removeItem(STORAGE_KEY);
        $("#admin-key").value = "";
        showLogin();
    });

    // ===================== Pagination =====================
    async function fetchPage(page, pageSize) {
        const url = `/api/admin/credentials?page=${page}&pageSize=${pageSize}`;
        return api(url);
    }

    // loadPage 切换到指定页并渲染；silent=true 表示定时刷新，不清屏、不重置滚动
    async function loadPage(page, silent = false) {
        if (state.isLoadingPage) return;
        page = Math.max(1, page | 0);
        state.isLoadingPage = true;
        if (!silent) setPagerLoading(true);
        try {
            const data = await fetchPage(page, PAGE_SIZE);
            state.currentPage = data.page || page;
            state.total = data.total || 0;
            state.available = data.available || 0;
            state.totalPages = Math.max(1, Math.ceil(state.total / PAGE_SIZE));
            state.currentID = data.currentId || 0;
            state.loadBalancingMode = data.loadBalancingMode || "priority";
            state.credentials = data.credentials || [];
            syncSelectionToCurrentPage();
            renderStats(data);
            renderLoadBalancing(data.loadBalancingMode);
            renderBulkBar();
            renderCurrentPage();
            renderPager();
            if (!silent) {
                window.scrollTo({ top: 0, behavior: "smooth" });
            }
            $("#last-refresh").textContent = "更新于 " + new Date().toLocaleTimeString("zh-CN");
        } catch (err) {
            handleAuthError(err);
            if (!silent) toast("加载失败：" + err.message, "error");
        } finally {
            state.isLoadingPage = false;
            setPagerLoading(false);
        }
    }

    function handleAuthError(err) {
        if (err.status === 401) {
            state.apiKey = "";
            localStorage.removeItem(STORAGE_KEY);
            $("#login-error").textContent = "登录已失效，请重新输入 Admin API Key";
            $("#login-error").classList.remove("hidden");
            showLogin();
        }
    }

    function setPagerLoading(loading) {
        const pager = $("#pager");
        if (!pager) return;
        pager.classList.toggle("loading", loading);
    }

    $("#refresh-btn").addEventListener("click", () => loadPage(state.currentPage));
    $("#reset-page-btn").addEventListener("click", resetCurrentPage);
    $("#load-page-balance-btn").addEventListener("click", loadCurrentPageBalances);
    $("#probe-credentials-btn").addEventListener("click", probeCredentials);
    $("#select-page-btn").addEventListener("click", toggleSelectCurrentPage);
    $("#clear-selection-btn").addEventListener("click", clearSelection);
    $("#bulk-refresh-btn").addEventListener("click", bulkRefreshSelected);
    $("#bulk-reset-btn").addEventListener("click", bulkResetSelected);
    $("#bulk-disable-btn").addEventListener("click", bulkDisableSelected);
    $("#bulk-enable-btn").addEventListener("click", bulkEnableSelected);
    $("#bulk-delete-btn").addEventListener("click", bulkDeleteSelected);

    function renderStats(data) {
        $("#stat-total").textContent = data.total || 0;
        $("#stat-available").textContent = data.available || 0;
        $("#stat-current").textContent = data.currentId ? "#" + data.currentId : "-";
        $("#topbar-subtitle").textContent =
            `${data.total} 个凭据 · ${data.available} 可用 · 负载 ${data.loadBalancingMode}`;
        state.suspendedRecovery = data.suspendedRecovery || null;
        renderSuspendedRecoveryStatus();
    }

    function renderSuspendedRecoveryStatus() {
        const el = $("#suspended-recovery-status");
        const s = state.suspendedRecovery;
        if (!s) {
            el.textContent = "挂起检测未运行";
            el.title = "";
            return;
        }
        if (s.running) {
            el.textContent = "挂起检测进行中";
            el.title = s.lastStartedAt ? `开始于 ${s.lastStartedAt}` : "";
            return;
        }
        if (!s.lastFinishedAt) {
            el.textContent = "挂起检测未运行";
            el.title = "";
            return;
        }
        el.textContent = `挂起检测 ${formatRelative(s.lastFinishedAt)} · 检测 ${s.checked || 0} / 恢复 ${s.recovered || 0} / 挂起 ${s.stillSuspended || 0} / 配额 ${s.quotaExhausted || 0} / 失败 ${s.failed || 0}`;
        el.title = `开始 ${s.lastStartedAt || "-"}\n结束 ${s.lastFinishedAt || "-"}`;
    }

    function renderLoadBalancing(mode) {
        $$(".lb-option").forEach((btn) => {
            btn.classList.toggle("active", btn.dataset.mode === mode);
        });
    }

    $$(".lb-option").forEach((btn) => {
        btn.addEventListener("click", async () => {
            const mode = btn.dataset.mode;
            if (mode === state.loadBalancingMode) return;
            try {
                await api("/api/admin/config/load-balancing", {
                    method: "PUT",
                    body: { mode },
                });
                state.loadBalancingMode = mode;
                renderLoadBalancing(mode);
                toast(`已切换到 ${mode === "priority" ? "优先级" : "均衡"} 模式`, "success");
            } catch (err) {
                toast("切换失败：" + err.message, "error");
            }
        });
    });

    function renderBulkBar() {
        const total = state.credentials.length;
        const selected = selectedCredentials();
        const selectableDisabled = selected.filter((c) => !c.disabled).length;
        const selectableEnabled = selected.filter((c) => c.disabled).length;
        const allSelected = total > 0 && selected.length === total;

        $("#bulk-selection-count").textContent = total
            ? `当前页已选 ${selected.length} / ${total} 个凭据`
            : "当前页没有凭据";
        $("#select-page-btn").textContent = allSelected ? "取消全选" : "全选本页";
        $("#select-page-btn").disabled = total === 0;
        $("#clear-selection-btn").disabled = selected.length === 0;
        $("#bulk-refresh-btn").disabled = selected.length === 0;
        $("#bulk-reset-btn").disabled = selected.length === 0;
        $("#bulk-disable-btn").disabled = selectableDisabled === 0;
        $("#bulk-enable-btn").disabled = selectableEnabled === 0;
        $("#bulk-delete-btn").disabled = selected.length === 0;
    }

    function toggleSelectCurrentPage() {
        const ids = currentPageIDs();
        if (!ids.length) return;
        const allSelected = ids.every((id) => state.selectedIDs.has(id));
        if (allSelected) {
            ids.forEach((id) => state.selectedIDs.delete(id));
        } else {
            ids.forEach((id) => state.selectedIDs.add(id));
        }
        renderCurrentPage();
        renderBulkBar();
    }

    function clearSelection() {
        if (state.selectedIDs.size === 0) return;
        state.selectedIDs.clear();
        renderCurrentPage();
        renderBulkBar();
    }

    function handleSelectionChange(ev) {
        const input = ev.currentTarget;
        const id = Number(input.dataset.selectId);
        if (!id) return;
        if (input.checked) {
            state.selectedIDs.add(id);
        } else {
            state.selectedIDs.delete(id);
        }
        input.closest(".cred-card")?.classList.toggle("is-selected", input.checked);
        renderBulkBar();
    }

    // Feather-style 线性图标，currentColor 跟随按钮文字色
    const ICONS = {
        refresh: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><polyline points="23 4 23 10 17 10"/><polyline points="1 20 1 14 7 14"/><path d="M3.51 9a9 9 0 0 1 14.85-3.36L23 10M1 14l4.64 4.36A9 9 0 0 0 20.49 15"/></svg>',
        reset: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><polyline points="1 4 1 10 7 10"/><path d="M3.51 15a9 9 0 1 0 2.13-9.36L1 10"/></svg>',
        sliders: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><line x1="4" y1="21" x2="4" y2="14"/><line x1="4" y1="10" x2="4" y2="3"/><line x1="12" y1="21" x2="12" y2="12"/><line x1="12" y1="8" x2="12" y2="3"/><line x1="20" y1="21" x2="20" y2="16"/><line x1="20" y1="12" x2="20" y2="3"/><line x1="1" y1="14" x2="7" y2="14"/><line x1="9" y1="8" x2="15" y2="8"/><line x1="17" y1="16" x2="23" y2="16"/></svg>',
        power: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M18.36 6.64a9 9 0 1 1-12.73 0"/><line x1="12" y1="2" x2="12" y2="12"/></svg>',
        play: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><polygon points="5 3 19 12 5 21 5 3" fill="currentColor" stroke="none"/></svg>',
        trash: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><polyline points="3 6 5 6 21 6"/><path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6m3 0V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2"/><line x1="10" y1="11" x2="10" y2="17"/><line x1="14" y1="11" x2="14" y2="17"/></svg>',
        user: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M20 21v-2a4 4 0 0 0-4-4H8a4 4 0 0 0-4 4v2"/><circle cx="12" cy="7" r="4"/></svg>',
        shield: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z"/></svg>',
        key: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M21 2l-2 2m-7.61 7.61a5.5 5.5 0 1 1-7.778 7.778 5.5 5.5 0 0 1 7.777-7.777zm0 0L15.5 7.5m0 0l3 3L22 7l-3-3m-3.5 3.5L19 4"/></svg>',
    };

    function authIcon(authMethod) {
        switch ((authMethod || "").toLowerCase()) {
            case "api_key":
                return ICONS.key;
            case "idc":
                return ICONS.shield;
            case "social":
            default:
                return ICONS.user;
        }
    }

    // ===================== Credential List =====================
    function renderCurrentPage() {
        const container = $("#credentials-list");
        if (!state.credentials.length) {
            container.innerHTML = `
                <div class="empty-state">
                    <div class="empty-icon">◌</div>
                    <div>${state.total === 0 ? '还没有凭据，点击右上角"添加凭据"开始。' : "当前页为空"}</div>
                </div>`;
            return;
        }
        container.innerHTML = state.credentials.map(renderCredCard).join("");
        $$(".cred-card").forEach(bindCardActions);
        $$("[data-select-id]").forEach((input) => {
            input.addEventListener("change", handleSelectionChange);
        });
        state.credentials.forEach((c) => renderBalanceSummary(c.id));
    }

    function bindCardActions(card) {
        if (!card || !card.dataset) return;
        const id = Number(card.dataset.id);
        card.querySelectorAll("[data-action]").forEach((btn) => {
            btn.addEventListener("click", (ev) => handleAction(ev, id));
        });
    }

    // ===================== Pager UI =====================
    function renderPager() {
        const pager = $("#pager");
        if (!pager) return;
        if (state.totalPages <= 1) {
            pager.innerHTML = "";
            pager.classList.add("hidden");
            return;
        }
        pager.classList.remove("hidden");
        const cur = state.currentPage;
        const total = state.totalPages;

        const pages = buildPageNumbers(cur, total);
        const nums = pages.map((p) => {
            if (p === "...") return `<span class="page-ellipsis">…</span>`;
            const active = p === cur ? " active" : "";
            return `<button class="page-num${active}" data-page="${p}">${p}</button>`;
        }).join("");

        pager.innerHTML = `
            <button class="page-btn" data-page="${Math.max(1, cur - 1)}" ${cur <= 1 ? "disabled" : ""}>上一页</button>
            ${nums}
            <button class="page-btn" data-page="${Math.min(total, cur + 1)}" ${cur >= total ? "disabled" : ""}>下一页</button>
            <span class="page-info">第 ${cur} / ${total} 页 · 共 ${state.total} 条</span>
        `;
        pager.querySelectorAll("[data-page]").forEach((btn) => {
            btn.addEventListener("click", () => {
                const p = Number(btn.dataset.page);
                if (!p || p === cur) return;
                loadPage(p);
            });
        });
    }

    // buildPageNumbers 生成类似 [1, '...', 4, 5, 6, '...', 20] 的页码数组
    function buildPageNumbers(cur, total) {
        if (total <= 7) {
            return Array.from({ length: total }, (_, i) => i + 1);
        }
        const pages = [1];
        const start = Math.max(2, cur - 1);
        const end = Math.min(total - 1, cur + 1);
        if (start > 2) pages.push("...");
        for (let i = start; i <= end; i++) pages.push(i);
        if (end < total - 1) pages.push("...");
        pages.push(total);
        return pages;
    }

    function renderCredCard(c) {
        const statusClass = dotStatus(c);
        const classes = ["cred-card"];
        if (c.isCurrent) classes.push("is-current");
        if (c.disabled) classes.push("is-disabled");
        if (state.selectedIDs.has(c.id)) classes.push("is-selected");

        const title = escape(c.email || (c.maskedApiKey ? c.maskedApiKey : `凭据 #${c.id}`));
        const badges = [];
        if (c.isCurrent)  badges.push(`<span class="badge badge-accent">当前活跃</span>`);
        if (c.authMethod) badges.push(`<span class="badge">${escape(c.authMethod)}</span>`);
        if (c.endpoint)   badges.push(`<span class="badge">${escape(c.endpoint)}</span>`);
        if (c.region)     badges.push(`<span class="badge">${escape(c.region)}</span>`);
        if (c.expiresAt) {
            const expiredAt = new Date(c.expiresAt).getTime();
            const past = !isNaN(expiredAt) && expiredAt < Date.now();
            const rel = formatRelative(c.expiresAt);
            const cls = past ? "badge badge-danger" : "badge";
            badges.push(`<span class="${cls}" title="到期时间 ${escape(c.expiresAt)}">${past ? "已过期" : "到期"} ${escape(rel)}</span>`);
        }
        if (c.subscriptionTitle) badges.push(`<span class="badge badge-success">${escape(c.subscriptionTitle)}</span>`);
        if (c.disabled)    badges.push(`<span class="badge badge-danger">已禁用${c.disabledReason ? "·" + escape(c.disabledReason) : ""}</span>`);
        if (c.suspended && !c.disabled) badges.push(`<span class="badge badge-danger">已挂起</span>`);
        if (c.quotaExhausted && !c.disabled) badges.push(`<span class="badge badge-warning">配额耗尽</span>`);
        if (c.rateLimitedUntil) badges.push(`<span class="badge badge-warning">限流中</span>`);
        if (c.hasProxy)    badges.push(`<span class="badge">代理</span>`);

        const meta = [
            `<span><b>优先级</b> ${c.priority}</span>`,
            `<span><b>成功</b> ${c.successCount}</span>`,
            `<span><b>失败</b> ${c.failureCount}</span>`,
        ];
        if (c.lastUsedAt) meta.push(`<span><b>最后</b> ${formatRelative(c.lastUsedAt)}</span>`);
        if (c.suspendedCheckedAt) meta.push(`<span><b>检测</b> ${formatRelative(c.suspendedCheckedAt)}</span>`);
        if (c.suspendedCheckDueAt) meta.push(`<span><b>下次</b> ${formatRelative(c.suspendedCheckDueAt)}</span>`);
        const failureNote = c.lastFailure
            ? `<div class="cred-failure" title="${escape(c.lastFailure)}">最近失败：${escape(c.lastFailure)}</div>`
            : "";

        return `
            <div class="${classes.join(" ")}" data-id="${c.id}">
                <div class="cred-status-col">
                    <label class="cred-select" title="选择凭据 #${c.id}">
                        <input type="checkbox" data-select-id="${c.id}" ${state.selectedIDs.has(c.id) ? "checked" : ""}>
                    </label>
                    <div class="status-dot ${statusClass}"></div>
                    <div class="cred-id">#${c.id}</div>
                    <div class="cred-auth-icon" title="${escape(c.authMethod || "social")}">${authIcon(c.authMethod)}</div>
                    <div class="cred-title" title="${title}">${title}</div>
                </div>
                <div class="cred-body">
                    <div class="cred-badges">${badges.join("")}</div>
                    <div class="cred-meta">${meta.join("")}</div>
                    ${failureNote}
                    <div class="cred-balance" id="balance-${c.id}"></div>
                </div>
                <div class="cred-actions">
                    <button class="btn btn-ghost" data-action="priority" title="修改优先级">
                        ${ICONS.sliders}<span class="btn-label">P${c.priority}</span>
                    </button>
                    <button class="btn btn-accent" data-action="refresh" title="强制刷新 Token">
                        ${ICONS.refresh}<span class="btn-label">刷新</span>
                    </button>
                    <button class="btn btn-warning" data-action="reset" title="重置失败计数">
                        ${ICONS.reset}<span class="btn-label">重置</span>
                    </button>
                    <button class="btn btn-wide ${c.disabled ? "btn-success" : "btn-ghost"}" data-action="toggle-disabled" title="${c.disabled ? "启用该凭据" : "禁用该凭据"}">
                        ${c.disabled ? ICONS.play : ICONS.power}<span class="btn-label">${c.disabled ? "启用" : "禁用"}</span>
                    </button>
                    <button class="btn btn-wide btn-danger" data-action="delete" title="删除该凭据">
                        ${ICONS.trash}<span class="btn-label">删除</span>
                    </button>
                </div>
            </div>
        `;
    }

    async function resetCurrentPage() {
        await runBatchRequests(currentPageIDs(), {
            action: "reset",
            trigger: $("#reset-page-btn"),
            emptyMessage: "当前页没有可重置的凭据",
            confirmText: (ids) => `确认重置当前页 ${ids.length} 个凭据的失败状态？`,
            successMessage: (count) => `已重置当前页 ${count} 个凭据`,
            failureLogLabel: "重置本页失败明细",
        });
    }

    async function bulkRefreshSelected() {
        await runBatchRequests(selectedCredentials().map((c) => c.id), {
            action: "refresh",
            trigger: $("#bulk-refresh-btn"),
            clearSelection: true,
            emptyMessage: "请先选择要刷新的凭据",
            confirmText: (ids) => `确认批量刷新 ${ids.length} 个凭据？`,
            afterSuccess: (id) => state.balanceCache.delete(id),
            successMessage: (count) => `已批量刷新 ${count} 个凭据`,
            failureLogLabel: "批量刷新失败明细",
        });
    }

    async function bulkResetSelected() {
        await runBatchRequests(selectedCredentials().map((c) => c.id), {
            action: "reset",
            trigger: $("#bulk-reset-btn"),
            clearSelection: true,
            emptyMessage: "请先选择要重置的凭据",
            confirmText: (ids) => `确认批量重置 ${ids.length} 个凭据的失败状态？`,
            successMessage: (count) => `已批量重置 ${count} 个凭据`,
            failureLogLabel: "批量重置失败明细",
        });
    }

    async function bulkDisableSelected() {
        const ids = selectedCredentials().filter((c) => !c.disabled).map((c) => c.id);
        await runBatchRequests(ids, {
            action: "disable",
            trigger: $("#bulk-disable-btn"),
            clearSelection: true,
            emptyMessage: "已选凭据里没有可禁用的项",
            confirmText: (items) => `确认批量禁用 ${items.length} 个凭据？`,
            successMessage: (count) => `已批量禁用 ${count} 个凭据`,
            failureLogLabel: "批量禁用失败明细",
        });
    }

    async function bulkEnableSelected() {
        const ids = selectedCredentials().filter((c) => c.disabled).map((c) => c.id);
        await runBatchRequests(ids, {
            action: "enable",
            trigger: $("#bulk-enable-btn"),
            clearSelection: true,
            emptyMessage: "已选凭据里没有可启用的项",
            confirmText: (items) => `确认批量启用 ${items.length} 个凭据？`,
            successMessage: (count) => `已批量启用 ${count} 个凭据`,
            failureLogLabel: "批量启用失败明细",
        });
    }

    async function bulkDeleteSelected() {
        await runBatchRequests(selectedCredentials().map((c) => c.id), {
            action: "delete",
            trigger: $("#bulk-delete-btn"),
            clearSelection: true,
            emptyMessage: "请先选择要删除的凭据",
            confirmText: (ids) => `确认批量删除 ${ids.length} 个凭据？此操作不可撤销。`,
            afterSuccess: (id) => state.balanceCache.delete(id),
            successMessage: (count) => `已批量删除 ${count} 个凭据`,
            failureLogLabel: "批量删除失败明细",
        });
    }

    function dotStatus(c) {
        if (c.disabled) return "danger";
        if (c.suspended || c.quotaExhausted) return "danger";
        if (c.rateLimitedUntil || c.failureCount > 0) return "warning";
        if (c.isCurrent) return "accent";
        return "ok";
    }

    // ===================== Balance =====================
    function bindBalanceLoader(id) {
        const btn = document.querySelector(`#balance-${id} [data-balance-id="${id}"]`);
        if (!btn) return;
        btn.addEventListener("click", () => loadBalance(id));
    }

    function renderBalancePlaceholder(id, text = "翻页不自动查询", actionLabel = "加载") {
        const box = $(`#balance-${id}`);
        if (!box) return;
        box.innerHTML = `
            <div class="balance-head">
                <span>余额</span>
                <button class="balance-load-btn" type="button" data-balance-id="${id}">${escape(actionLabel)}</button>
            </div>
            <div class="balance-empty">${escape(text)}</div>
        `;
        bindBalanceLoader(id);
    }

    function renderBalanceLoading(id) {
        const box = $(`#balance-${id}`);
        if (!box) return;
        box.innerHTML = `
            <div class="balance-head">
                <span>余额</span>
                <span class="balance-text">查询中…</span>
            </div>
            <div class="balance-bar"><div class="balance-fill loading"></div></div>
        `;
    }

    function renderBalanceSummary(id) {
        const cached = state.balanceCache.get(id);
        if (cached && cached.data) {
            renderBalance(id, cached.data);
            return;
        }
        renderBalancePlaceholder(id);
    }

    async function loadBalance(id) {
        const cached = state.balanceCache.get(id);
        if (cached && Date.now() - cached.ts < 60000) {
            renderBalance(id, cached.data);
            return true;
        }
        renderBalanceLoading(id);
        try {
            const data = await api(`/api/admin/credentials/${id}/balance`);
            state.balanceCache.set(id, { data, ts: Date.now() });
            renderBalance(id, data);
            return true;
        } catch (err) {
            renderBalance(id, null, err.message);
            return false;
        }
    }

    async function loadCurrentPageBalances() {
        const ids = currentPageIDs();
        if (!ids.length) {
            toast("当前页没有可加载的凭据", "info");
            return;
        }

        const btn = $("#load-page-balance-btn");
        btn.disabled = true;
        let success = 0;
        let failed = 0;

        try {
            for (let i = 0; i < ids.length; i += BALANCE_BATCH_CONCURRENCY) {
                const chunk = ids.slice(i, i + BALANCE_BATCH_CONCURRENCY);
                const results = await Promise.all(chunk.map((id) => loadBalance(id)));
                results.forEach((ok) => {
                    if (ok) success++;
                    else failed++;
                });
            }
            const type = failed > 0 ? "warning" : "success";
            toast(`本页额度加载完成：成功 ${success} 条，失败 ${failed} 条`, type, 5000);
        } finally {
            btn.disabled = false;
        }
    }

    function renderBalance(id, data, errMsg) {
        const box = $(`#balance-${id}`);
        if (!box) return;
        if (errMsg || !data) {
            renderBalancePlaceholder(id, errMsg || "暂无数据", "重试");
            return;
        }
        const pct = Math.min(100, Math.max(0, data.usagePercentage || 0));
        let cls = "";
        if (pct >= 90) cls = "danger";
        else if (pct >= 70) cls = "warning";
        const reset = data.nextResetAt ? ` · 重置 ${formatResetAt(data.nextResetAt)}` : "";
        box.innerHTML = `
            <div class="balance-head">
                <span>${escape(data.subscriptionTitle || "余额")}${reset}</span>
                <span class="balance-text">${data.currentUsage.toFixed(0)} / ${data.usageLimit.toFixed(0)} · ${pct.toFixed(1)}%</span>
            </div>
            <div class="balance-bar"><div class="balance-fill ${cls}" style="width:${pct}%"></div></div>
        `;
    }

    // ===================== Actions =====================
    async function handleAction(ev, id) {
        const btn = ev.currentTarget;
        const action = btn.dataset.action;
        btn.disabled = true;
        try {
            switch (action) {
                case "priority":
                    showPriorityModal(id);
                    break;
                case "refresh":
                    await api(`/api/admin/credentials/${id}/refresh`, { method: "POST" });
                    toast("刷新成功", "success");
                    state.balanceCache.delete(id);
                    loadPage(state.currentPage);
                    break;
                case "reset":
                    await api(`/api/admin/credentials/${id}/reset`, { method: "POST" });
                    toast("已重置失败计数", "success");
                    loadPage(state.currentPage);
                    break;
                case "toggle-disabled": {
                    const cred = state.credentials.find((c) => c.id === id);
                    const disabled = !(cred && cred.disabled);
                    await api(`/api/admin/credentials/${id}/disabled`, {
                        method: "POST",
                        body: { disabled },
                    });
                    toast(disabled ? "已禁用" : "已启用", "success");
                    loadPage(state.currentPage);
                    break;
                }
                case "delete":
                    if (!confirm(`确认删除凭据 #${id}？此操作不可撤销。`)) break;
                    await api(`/api/admin/credentials/${id}`, { method: "DELETE" });
                    state.balanceCache.delete(id);
                    toast("已删除", "success");
                    // 删除后：整体重建前 N 页（总数已变）
                    loadPage(state.currentPage);
                    break;
            }
        } catch (err) {
            toast("操作失败：" + err.message, "error");
        } finally {
            btn.disabled = false;
        }
    }

    // ===================== Add Modal =====================
    const addModal = $("#add-modal");
    const addForm = $("#add-form");

    function syncAuthGroup() {
        const method = $("#add-auth-method").value;
        $$("#add-form .auth-group").forEach((g) => {
            const list = (g.dataset.auth || "").split(/\s+/);
            g.classList.toggle("active", list.includes(method));
        });
    }

    $("#add-btn").addEventListener("click", () => {
        addForm.reset();
        $("#add-auth-method").value = "social";
        $("#add-error").classList.add("hidden");
        syncAuthGroup();
        addModal.classList.remove("hidden");
    });

    // ===================== Purge Invalid =====================
    async function probeCredentials() {
        const btn = $("#probe-credentials-btn");
        btn.disabled = true;
        try {
            const data = await api("/api/admin/credentials/probe", {
                method: "POST",
                body: {
                    concurrency: 12,
                    timeoutSecond: 20,
                    forceRefresh: false,
                    includeManual: false,
                },
            });
            const checked = data.checked || 0;
            const available = data.available || 0;
            const suspended = data.suspended || 0;
            const quota = data.quotaExhausted || 0;
            const rateLimited = data.rateLimited || 0;
            const invalid = data.invalid || 0;
            const failed = data.failed || 0;
            const duration = data.durationMs || 0;
            const type = available > 0 ? "success" : (failed > 0 || suspended > 0 ? "warning" : "info");
            toast(`探测 ${checked} 条，用时 ${duration}ms；可用 ${available}，挂起 ${suspended}，配额 ${quota}，限流 ${rateLimited}，失效 ${invalid}，失败 ${failed}`, type, 6000);
            await loadPage(state.currentPage);
        } catch (err) {
            toast("探测失败：" + err.message, "error");
        } finally {
            btn.disabled = false;
        }
    }

    $("#recover-suspended-btn").addEventListener("click", async () => {
        const btn = $("#recover-suspended-btn");
        btn.disabled = true;
        try {
            const data = await api("/api/admin/credentials/recover-suspended", { method: "POST" });
            if (data.running) {
                toast(data.message || "挂起检测已在进行", "info", 4000);
                return;
            }
            const checked = data.checked || 0;
            const recovered = data.recovered || 0;
            const stillSuspended = data.stillSuspended || 0;
            const quotaExhausted = data.quotaExhausted || 0;
            const failed = data.failed || 0;
            const type = recovered > 0 ? "success" : (failed > 0 ? "warning" : "info");
            toast(`检测 ${checked} 条，恢复 ${recovered} 条，仍挂起 ${stillSuspended} 条，配额耗尽 ${quotaExhausted} 条，失败 ${failed} 条`, type, 5000);
            await loadPage(state.currentPage);
        } catch (err) {
            toast("检测失败：" + err.message, "error");
        } finally {
            btn.disabled = false;
        }
    });

    $("#purge-suspended-btn").addEventListener("click", async () => {
        const suspended = state.credentials.filter((c) => c.suspended);
        const hint = suspended.length
            ? `当前页可见挂起凭据 ${suspended.length} 条（服务端会扫描所有页并清理）。`
            : "当前页未见挂起凭据，但服务端仍会扫描全部凭据。";
        if (!confirm(`${hint}\n将删除所有当前处于 suspended 状态的凭据文件。\n\n确认清理？此操作不可恢复。`)) {
            return;
        }
        try {
            const data = await api("/api/admin/credentials/purge-suspended", { method: "POST" });
            state.selectedIDs.clear();
            toast(`已清理 ${data.removed} 条挂起凭据`, data.removed > 0 ? "success" : "info");
            loadPage(1);
        } catch (err) {
            toast("清理失败：" + err.message, "error");
        }
    });

    $("#purge-btn").addEventListener("click", async () => {
        const invalid = state.credentials.filter((c) =>
            c.disabled && (c.disabledReason === "too_many_failures" || c.disabledReason === "invalid_grant")
        );
        const hint = invalid.length
            ? `当前页可见失效凭据 ${invalid.length} 条（服务端会扫描所有页并清理）。`
            : "当前页未见失效凭据，但服务端仍会扫描全部凭据。";
        if (!confirm(`${hint}\n将保留：suspended / quotaExhausted / rateLimited / 手动禁用。\n\n确认清理？此操作会删除磁盘文件，不可恢复。`)) {
            return;
        }
        try {
            const data = await api("/api/admin/credentials/purge-invalid", { method: "POST" });
            state.selectedIDs.clear();
            toast(`已清理 ${data.removed} 条失效凭据`, data.removed > 0 ? "success" : "info");
            loadPage(1);
        } catch (err) {
            toast("清理失败：" + err.message, "error");
        }
    });

    // ===================== Import =====================
    const importInput = $("#import-input");
    $("#import-btn").addEventListener("click", () => importInput.click());
    importInput.addEventListener("change", async (ev) => {
        const files = [...(ev.target.files || [])];
        ev.target.value = ""; // 允许重复选同一批文件
        if (!files.length) return;
        const fd = new FormData();
        for (const f of files) fd.append("files", f, f.name);
        try {
            const resp = await fetch("/api/admin/credentials/import", {
                method: "POST",
                headers: { "x-api-key": state.apiKey },
                body: fd,
            });
            const text = await resp.text();
            let data = null;
            if (text) { try { data = JSON.parse(text); } catch {} }
            if (!resp.ok) {
                throw new Error((data && data.error && data.error.message) || `HTTP ${resp.status}`);
            }
            const msg = `导入完成：新增 ${data.imported}，跳过 ${data.skipped}` +
                        (data.errors && data.errors.length ? `，失败 ${data.errors.length}` : "");
            toast(msg, data.errors && data.errors.length ? "warning" : "success");
            if (data.errors && data.errors.length) {
                console.warn("导入错误明细:", data.errors);
            }
            // 回到第一页刷新展示
            loadPage(1);
        } catch (err) {
            toast("导入失败：" + err.message, "error");
        }
    });
    $("#add-close").addEventListener("click", () => addModal.classList.add("hidden"));
    $("#add-cancel").addEventListener("click", () => addModal.classList.add("hidden"));
    addModal.addEventListener("click", (ev) => {
        if (ev.target === addModal) addModal.classList.add("hidden");
    });
    $("#add-auth-method").addEventListener("change", syncAuthGroup);

    addForm.addEventListener("submit", async (ev) => {
        ev.preventDefault();
        const fd = new FormData(addForm);
        const body = {};
        for (const [k, v] of fd.entries()) {
            if (typeof v === "string" && v.trim() !== "") {
                body[k] = v.trim();
            }
        }
        if (body.priority != null) body.priority = Number(body.priority) || 0;
        try {
            const resp = await api("/api/admin/credentials", { method: "POST", body });
            toast(`已添加凭据 #${resp.credentialId}`, "success");
            addModal.classList.add("hidden");
            // 新增凭据后回到第一页
            loadPage(1);
        } catch (err) {
            $("#add-error").textContent = err.message;
            $("#add-error").classList.remove("hidden");
        }
    });

    // ===================== Priority Modal =====================
    const priorityModal = $("#priority-modal");
    function showPriorityModal(id) {
        state.editingPriorityID = id;
        const cred = state.credentials.find((c) => c.id === id);
        priorityModal.querySelector("input[name=priority]").value = cred ? cred.priority : 0;
        priorityModal.classList.remove("hidden");
    }
    $("#priority-close").addEventListener("click", () => priorityModal.classList.add("hidden"));
    $("#priority-cancel").addEventListener("click", () => priorityModal.classList.add("hidden"));
    priorityModal.addEventListener("click", (ev) => {
        if (ev.target === priorityModal) priorityModal.classList.add("hidden");
    });
    $("#priority-form").addEventListener("submit", async (ev) => {
        ev.preventDefault();
        const priority = Number(new FormData(ev.currentTarget).get("priority")) || 0;
        try {
            await api(`/api/admin/credentials/${state.editingPriorityID}/priority`, {
                method: "POST",
                body: { priority },
            });
            toast("已更新优先级", "success");
            priorityModal.classList.add("hidden");
            loadPage(state.currentPage);
        } catch (err) {
            toast("更新失败：" + err.message, "error");
        }
    });

    // ===================== Init =====================
    initTheme();
    const saved = localStorage.getItem(STORAGE_KEY);
    if (saved) {
        state.apiKey = saved;
        api("/api/admin/credentials?page=1&pageSize=1")
            .then(showMain)
            .catch((err) => {
                state.apiKey = "";
                localStorage.removeItem(STORAGE_KEY);
                if (err.status === 401) {
                    $("#login-error").textContent = "保存的 Admin API Key 已失效";
                    $("#login-error").classList.remove("hidden");
                }
                showLogin();
            });
    } else {
        showLogin();
    }
})();
