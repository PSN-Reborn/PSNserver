"use strict";

const byId = (id) => document.getElementById(id);
const notice = byId("notice");
let token = "";
let section = "overview";
let page = 0;
let query = "";
let loadVersion = 0;
let newsID = null;

async function api(path, method = "GET", body) {
    const headers = {};
    if (token) headers.Authorization = `Bearer ${token}`;
    if (body !== undefined && !(body instanceof FormData)) {
        headers["Content-Type"] = "application/json";
        body = JSON.stringify(body);
    }
    const response = await fetch(path, {method, headers, body, cache: "no-store"});
    if (!response.ok) {
        if (response.status === 401 && token) signOut();
        const data = await response.json().catch(() => ({}));
        throw new Error(data.error || `HTTP ${response.status}`);
    }
    if (response.status !== 204) return response.json();
}

function signOut() {
    token = "";
    loadVersion++;
    byId("results").replaceChildren();
    byId("client-secret").textContent = "";
    editNews();
    byId("password").reset();
    byId("password").hidden = true;
    byId("password-toggle").setAttribute("aria-expanded", "false");
    byId("login").hidden = false;
    byId("panel").hidden = true;
    byId("logout").hidden = true;
}

function run(action) {
    return async (event) => {
        event.preventDefault();
        notice.textContent = "";
        try { await action(event); }
        catch (error) { notice.textContent = error.message; }
    };
}

function node(tag, text) {
    const element = document.createElement(tag);
    element.textContent = text;
    return element;
}

function control(form, name, label, options) {
    const wrapper = node("label", label);
    const input = document.createElement(options ? "select" : "input");
    input.name = name;
    input.required = true;
    if (options) {
        for (const [value, title] of Object.entries(options)) {
            const option = node("option", title);
            option.value = value;
            input.append(option);
        }
    } else {
        input.maxLength = 500;
    }
    wrapper.append(input);
    form.append(wrapper);
}

function actionForm(card, label, options, submit) {
    const form = document.createElement("form");
    control(form, "choice", label, options);
    control(form, "note", "Причина / примечание");
    const button = node("button", "Сохранить");
    form.append(button);
    form.addEventListener("submit", run(async () => {
        const fields = new FormData(form);
        button.disabled = true;
        try {
            await submit(fields.get("choice"), fields.get("note"));
            await load();
            notice.textContent = "Изменение сохранено.";
        } finally { button.disabled = false; }
    }));
    card.append(form);
}

function render(item) {
    const card = document.createElement("article");
    switch (section) {
        case "overview":
            card.append(node("h2", "Состояние сервиса"), node("p", `Аккаунты: ${item.accounts} · Активные: ${item.active_accounts} · Жалобы в очереди: ${item.pending_reports} · OAuth-клиенты: ${item.oauth_clients}`));
            break;
        case "users":
            card.append(node("h2", item.online_id), node("p", `${item.id} · ${item.display_name} · ${item.status}${item.administrator ? " · администратор" : ""}`));
            if (!item.administrator) actionForm(card, "Статус", {active: "Активен", suspended: "Приостановлен", banned: "Заблокирован"}, (status, reason) => api(`/v1/admin/users/${item.id}/status`, "PATCH", {status, reason}));
            break;
        case "news": {
            card.append(node("h2", item.title), node("p", `${item.published_at ? "Опубликована" : "Черновик"} · ${item.editor} · ${item.updated_at}`), node("pre", item.body));
            const edit = node("button", "Редактировать");
            edit.addEventListener("click", () => {
                editNews(item);
                byId("news").elements.title.focus();
            });
            card.append(edit);
            if (item.published_at) {
                const link = node("a", "Открыть опубликованную новость");
                link.href = `/nsx/whatsnew/news/${item.id}`;
                card.append(" ", link);
            }
            break;
        }
        case "reports": {
            card.append(node("h2", `Жалоба №${item.message_id}: ${item.sender}`), node("p", `Получатель: ${item.reporter} · Причина: ${item.reason} · ${item.created_at}`), node("pre", item.body));
            const account = node("button", "Открыть аккаунт отправителя");
            account.addEventListener("click", run(() => openSection("users", item.sender_id)));
            card.append(account);
            if (item.decision) card.append(node("p", `${item.decision} · ${item.reviewer} · ${item.reviewed_at} · ${item.review_note}`));
            else actionForm(card, "Решение", {dismissed: "Отклонить", actioned: "Меры приняты"}, (decision, note) => api(`/v1/admin/reports/${item.message_id}`, "PATCH", {decision, note}));
            break;
        }
        case "audit":
            card.append(node("h2", `${item.target}: ${item.previous_status} → ${item.status}`), node("p", `${item.actor} · ${item.created_at}`), node("pre", item.reason));
            break;
        case "oauth": {
            card.append(node("h2", `${item.name} (${item.client_id})`), node("p", `${item.public_client ? "Публичный" : "Конфиденциальный"} · ${item.allowed_scopes.join(" ")}`), node("pre", item.redirect_uris.join("\n")));
            const remove = node("button", "Удалить OAuth-клиент");
            remove.addEventListener("click", run(async () => {
                if (!confirm(`Удалить ${item.client_id} и отозвать связанные токены?`)) return;
                await api(`/v1/admin/oauth/clients/${encodeURIComponent(item.client_id)}`, "DELETE");
                await load();
            }));
            card.append(remove);
            break;
        }
    }
    return card;
}

async function load() {
    const version = ++loadVersion;
    const params = new URLSearchParams({page, q: query});
    const data = await api(`/v1/admin/panel/${section}?${params}`);
    if (version !== loadVersion) return;
    byId("results").replaceChildren(...(data.items.length ? data.items.map(render) : [node("p", "Нет записей.")]));
    byId("prev").disabled = page === 0;
    byId("next").disabled = !data.has_more;
    byId("page").textContent = `Страница ${page + 1}`;
}

async function openSection(value, filter = "") {
    section = value;
    page = 0;
    query = filter;
    byId("search").hidden = section !== "users";
    byId("search").elements.q.value = filter;
    byId("oauth").hidden = section !== "oauth";
    byId("news").hidden = section !== "news";
    editNews();
    byId("client-secret").textContent = "";
    byId("results").replaceChildren();
    byId("prev").disabled = true;
    byId("next").disabled = true;
    for (const button of document.querySelectorAll("[data-section]")) {
        button.setAttribute("aria-current", button.dataset.section === section ? "page" : "false");
    }
    await load();
}

byId("login").addEventListener("submit", run(async (event) => {
    const form = event.currentTarget;
    const fields = new FormData(form);
    const button = form.querySelector("button");
    button.disabled = true;
    form.elements.password.value = "";
    try {
        const credentials = await api("/v1/auth/login", "POST", {email: fields.get("email"), password: fields.get("password"), client_id: "admin-panel"});
        token = credentials.access_token;
        await openSection("overview");
        form.hidden = true;
        byId("panel").hidden = false;
        byId("logout").hidden = false;
    } catch (error) {
        if (token) await api("/v1/auth/logout", "POST").catch(() => {});
        signOut();
        throw error;
    } finally { button.disabled = false; }
}));
byId("logout").addEventListener("click", run(async () => {
    try { await api("/v1/auth/logout", "POST"); }
    finally { signOut(); }
}));
byId("password-toggle").addEventListener("click", () => {
    const form = byId("password");
    form.hidden = !form.hidden;
    byId("password-toggle").setAttribute("aria-expanded", String(!form.hidden));
    if (form.hidden) form.reset();
    else form.elements.current.focus();
});
byId("password").addEventListener("submit", run(async (event) => {
    const form = event.currentTarget;
    const fields = new FormData(form);
    const button = form.querySelector("button");
    form.reset();
    button.disabled = true;
    try {
        await api("/v1/auth/password", "POST", {current_password: fields.get("current"), new_password: fields.get("replacement")});
        signOut();
        notice.textContent = "Пароль изменён. Войдите снова.";
    } finally { button.disabled = false; }
}));
for (const button of document.querySelectorAll("[data-section]")) button.addEventListener("click", run(() => openSection(button.dataset.section)));
byId("search").addEventListener("submit", run((event) => openSection("users", new FormData(event.currentTarget).get("q"))));
byId("prev").addEventListener("click", run(async () => { page--; await load(); }));
byId("next").addEventListener("click", run(async () => { page++; await load(); }));
function editNews(item) {
    const form = byId("news");
    form.reset();
    newsID = item?.id ?? null;
    byId("news-editor").textContent = item ? `Редактирование №${item.id}` : "Новая новость";
    form.elements.title.value = item?.title ?? "";
    form.elements.body.value = item?.body ?? "";
    form.elements.state.value = item?.published_at ? "published" : "draft";
    form.elements.image.required = !item;
}

byId("news-new").addEventListener("click", () => editNews());
byId("news").addEventListener("submit", run(async (event) => {
    const form = event.currentTarget;
    const fields = new FormData(form);
    if (!form.elements.image.files.length) fields.delete("image");
    const button = form.querySelector('button[type="submit"]');
    button.disabled = true;
    try {
        await api(newsID ? `/v1/admin/news/${newsID}` : "/v1/admin/news", newsID ? "PUT" : "POST", fields);
        if (section === "news" && token) {
            editNews();
            await load();
        }
        notice.textContent = fields.get("state") === "published" ? "Новость опубликована в What’s New." : "Черновик сохранён.";
    } finally { button.disabled = false; }
}));
byId("oauth").addEventListener("submit", run(async (event) => {
    const form = event.currentTarget;
    const fields = new FormData(form);
    const response = await api(`/v1/admin/oauth/clients/${encodeURIComponent(fields.get("id"))}`, "PUT", {
        name: fields.get("name"), public: fields.has("public"),
        redirect_uris: fields.get("redirects").trim().split(/\s+/), scopes: fields.get("scopes").trim().split(/\s+/),
    });
    byId("client-secret").textContent = response.client_secret ? `Секрет (показывается один раз): ${response.client_secret}` : "Публичный клиент зарегистрирован.";
    await load();
}));
