"use strict";

const byId = (id) => document.getElementById(id);
const notice = byId("notice");
let token = "";
let section = "overview";
let page = 0;
let query = "";
let loadVersion = 0;
let newsID = null;
let monitorSession;
let playersTimer;
const sections = {
    overview: ["Обзор сети", "Сообщество и инфраструктура в одном поле зрения."],
    users: ["Игроки", "Подключения, игровая активность и управление аккаунтами."],
    sessions: ["Сессии", "Действующие API-сессии. PS3-подключения отображаются в карточках игроков."],
    games: ["Игры и сервисы", "Эффективная конфигурация Discovery. Доступность в игре проверяется отдельно."],
    rooms: ["Комнаты", "Сессии игроков в общих игровых сервисах."],
    leaderboards: ["Лидерборды", "Таблицы результатов и политики записи Score."],
    diagnostics: ["Диагностика", "Версия сервера, инфраструктура и маршруты."],
    reports: ["Жалобы", "Обращения игроков и решения модерации."],
    audit: ["Журнал действий", "Кто, когда и по какой причине изменил статус аккаунта."],
    oauth: ["Интеграции", "Клиенты OAuth и разрешения приложений."],
    news: ["Новости", "Публикации для What’s New в XMB."],
    store: ["PlayStation Store", "Загрузка пакетов PS3 и управление публичным каталогом Reborn."]
};
const formatDate = (value) => value ? new Date(value).toLocaleString("ru-RU") : "нет данных";

async function api(path, method = "GET", body) {
    const headers = {};
    const requestToken = token;
    if (requestToken) headers.Authorization = `Bearer ${requestToken}`;
    if (body instanceof Blob) {
        headers["Content-Type"] = "application/octet-stream";
    } else if (body !== undefined && !(body instanceof FormData)) {
        headers["Content-Type"] = "application/json";
        body = JSON.stringify(body);
    }
    const response = await fetch(path, {method, headers, body, cache: "no-store"});
    if (!response.ok) {
        if (response.status === 401 && requestToken && token === requestToken) signOut();
        const data = await response.json().catch(() => ({}));
        throw new Error(data.error || `HTTP ${response.status}`);
    }
    if (response.status !== 204) return response.json();
}

function signOut() {
    token = "";
    loadVersion++;
    stopMonitor();
    clearTimeout(playersTimer);
    byId("results").replaceChildren();
    byId("client-secret").textContent = "";
    editNews();
    byId("store-upload").reset();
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

function showPlayerPresence(element, player) {
    if (player.online) {
        element.textContent = player.game ? `В игре: ${player.game}` : "В сети";
    } else {
        element.textContent = player.last_online_at ? `Не в сети · ${formatDate(player.last_online_at)}` : "Не в сети";
    }
    element.className = player.online ? "player-online" : "player-meta";
}

function showPlayerPlus(card, enabled) {
    card.querySelector(".player-plus").hidden = !enabled;
    const button = card.querySelector(".plus-badge");
    button.textContent = enabled ? "Снять значок Plus" : "Выдать значок Plus";
    button.setAttribute("aria-pressed", String(enabled));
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
            card.append(node("h2", "Сообщество Reborn"));
            { const grid = node("div", ""); grid.className = "stat-grid";
              for (const [label, value] of [["Аккаунты",item.accounts],["Активные аккаунты",item.active_accounts],["Ожидают решения",item.pending_reports],["Интеграции",item.oauth_clients]]) {
                  const stat = node("div", ""); stat.className="stat"; stat.append(node("strong",value),node("span",label)); grid.append(stat);
              } card.append(grid); }
            break;
        case "users": {
            const header = node("div", "");
            header.className = "player-header";
            const avatar = node("div", item.online_id.slice(0, 2).toUpperCase());
            avatar.className = "avatar";
            if (item.avatar_url) {
                const image = document.createElement("img");
                image.alt = "";
                image.loading = "lazy";
                image.referrerPolicy = "no-referrer";
                image.addEventListener("error", () => image.remove(), {once: true});
                image.src = item.avatar_url;
                avatar.append(image);
            }
            const profile = node("div", "");
            const presence = node("p", "");
            presence.dataset.playerPresence = item.id;
            showPlayerPresence(presence, item);
            const name = node("h2", item.online_id);
            const plus = node("span", "Plus");
            const plusIcon = node("img", ""); plusIcon.src="/admin/ps-plus.svg";plusIcon.alt="";plusIcon.width=20;plusIcon.height=20;
            plus.prepend(plusIcon);plus.title="Plus Reborn";
            plus.className = "player-plus";
            name.append(plus);
            profile.append(name, node("p", item.display_name), presence);
            header.append(avatar, profile);
            const status = {active: "Активен", suspended: "Приостановлен", banned: "Заблокирован"};
            card.append(header, node("p", `${status[item.status] ?? item.status}${item.administrator ? " · администратор" : ""} · Регистрация: ${formatDate(item.created_at)}`), node("code", item.id));
            if (item.suspended_until) card.append(node("p",`Блокировка до: ${formatDate(item.suspended_until)}`));
            const history=node("button","История действий");
            history.addEventListener("click",run(()=>openSection("audit",item.id)));card.append(history);
            const badge = node("button", "");
            badge.className = "plus-badge";
            badge.addEventListener("click", run(async () => {
                const enabled = badge.getAttribute("aria-pressed") !== "true";
                badge.disabled = true;
                try {
                    await api(`/v1/admin/users/${item.id}/plus-badge`, "PATCH", {enabled});
                    showPlayerPlus(card, enabled);
                    if (section === "users" && token) await load();
                } finally { badge.disabled = false; }
            }));
            card.append(badge);
            showPlayerPlus(card, item.plus_badge);
            if (!item.administrator) actionForm(card, "Статус", {active: "Активен", suspended: "Приостановлен", banned: "Заблокирован"}, (status, reason) => api(`/v1/admin/users/${item.id}/status`, "PATCH", {status, reason}));
            if (!item.administrator) {
                const details=node("details", ""); details.append(node("summary","Временная блокировка и сессии"));
                const timed=node("form", "");
                control(timed,"until","Заблокировать до"); timed.elements.until.type="datetime-local";
                control(timed,"reason","Причина"); timed.append(node("button","Применить срок"));
                timed.addEventListener("submit",run(async()=>{
                    const until=new Date(timed.elements.until.value).toISOString();
                    if (!confirm(`Приостановить аккаунт ${item.online_id} до ${formatDate(until)}? Действующие сессии будут отозваны.`)) return;
                    await api(`/v1/admin/users/${item.id}/status`,"PATCH",{status:"suspended",reason:timed.elements.reason.value,until}); await load();
                }));
                details.append(timed);
                const revoke=node("form", ""); control(revoke,"reason","Причина отзыва сессий"); revoke.append(node("button","Отозвать все сессии"));
                revoke.addEventListener("submit",run(async()=>{
                    if (!confirm(`Отозвать все сессии ${item.online_id}? Для дальнейшего доступа потребуется повторный вход.`)) return;
                    await api(`/v1/admin/users/${item.id}/revoke-sessions`,"POST",{reason:revoke.elements.reason.value}); notice.textContent="Сессии отозваны. Старые билеты недействительны.";
                })); details.append(revoke); card.append(details);
            }
            break;
        }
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
        case "store": {
            const path = `/v1/store/packages/${item.content_id}`;
            card.append(node("h2", item.title), node("p", `${item.category} · ${item.content_id} · ${item.byte_size.toLocaleString("ru-RU")} байт`), node("p", item.published_at ? "Опубликован" : "Черновик"), node("pre", item.description), node("p", `SHA-256: ${item.sha256}`));
            const publish = node("button", item.published_at ? "Снять с публикации" : "Опубликовать");
            publish.addEventListener("click", run(async () => {
                if (!item.published_at && !confirm(`Опубликовать «${item.title}» для свободного скачивания?`)) return;
                await api(`/v1/admin/store/packages/${item.content_id}`, "PATCH", {published: !item.published_at});
                await load();
            }));
            card.append(publish);
            if (item.published_at) {
                const link = node("a", "Скачать PKG");
                link.href = path;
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
            card.append(node("h2", `${item.target || "Система"} · ${item.action}`), node("p", `${item.actor} · ${formatDate(item.created_at)}`), node("pre", item.reason));
            break;
        case "sessions":
            card.append(node("h2",item.online_id),node("p",`Клиент: ${item.client_id}`),node("p",`Создана: ${formatDate(item.created_at)} · Активность: ${formatDate(item.last_activity_at)}`),node("p",`Истекает: ${formatDate(item.expires_at)}`));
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
    clearTimeout(playersTimer);
    const version = ++loadVersion;
    if (section === "rooms") {
        const data = await api(`/v1/admin/rooms?page=${page}`);
        if (version !== loadVersion) return;
        const cards=data.items.map(room=>{
            const card=node("article", ""); card.append(node("h2",`${room.title} · ${room.kind}`),node("code",room.id),node("p",`Хост: ${room.host}`),node("p",`${room.members.length} / ${room.max_members} · ${room.open ? "Открыта" : "Закрыта"} · ${formatDate(room.created_at)}`));
            const list=node("ul", "");for(const member of room.members)list.append(node("li",`${member.name || member.id} · ${formatDate(member.joined_at)}`));card.append(list);return card;
        });
        byId("results").replaceChildren(...(cards.length?cards:[node("article","Активных комнат нет.")]));
        byId("prev").disabled=page===0;byId("next").disabled=!data.has_more;byId("page").textContent=`Страница ${page+1}`;
        return;
    }
    if (section === "leaderboards") {
        const data = await api("/v1/admin/leaderboards");
        if (version !== loadVersion) return;
        byId("results").replaceChildren();
        const moderation=node("article","");
        moderation.append(node("h2","Модерация отдельных результатов"));
        const openModeration=node("button","Загрузить записи для модерации");
        const records=node("div","");moderation.append(openModeration,records);byId("results").append(moderation);
        async function showModeration(offset=0){
            openModeration.disabled=true;
            try {
                const response=await api(`/v1/admin/score/entries?offset=${offset}`);
                if(version!==loadVersion)return;
                records.replaceChildren();
                for(const entry of response.items){
                    const form=node("form","");
                    form.append(node("p",`${entry.title} / ${entry.board} · ${entry.display_name || entry.account} · sub ${entry.sub} · ${entry.score}`));
                    control(form,"reason","Причина удаления");
                    const remove=node("button","Удалить результат");remove.type="submit";form.append(remove);
                    form.addEventListener("submit",run(async()=>{
                        if(!confirm("Удалить этот результат без возможности восстановления? Причина и прежний результат сохранятся в аудите."))return;
                        remove.disabled=true;
                        try {
                            const result=await api("/v1/admin/score/delete","POST",{title:entry.title,board:entry.board,account:entry.account,sub:entry.sub,score:entry.score,updated:entry.updated,reason:form.elements.reason.value});
                            await showModeration(offset);notice.textContent=`Результат удалён. Аудит Score №${result.audit_id}.`;
                        }finally{remove.disabled=false;}
                    }));records.append(form);
                }
                if(!response.items.length)records.append(node("p","Записей нет."));
                const prev=node("button","Предыдущие записи"),next=node("button","Следующие записи");
                prev.disabled=offset===0;next.disabled=!response.has_more;
                prev.addEventListener("click",run(()=>showModeration(Math.max(0,offset-50))));next.addEventListener("click",run(()=>showModeration(offset+50)));
                records.append(prev,next);
            }finally{openModeration.disabled=false;}
        }
        openModeration.addEventListener("click",run(()=>showModeration()));
        for (const board of data.boards || []) {
            const card = node("article", "");
            card.append(node("h2", board.name || board.id), node("code", board.id));
            const button = node("button", "Показать результаты");
            const detail = node("div", ""); detail.className = "ranking-detail";
            async function showScores(offset = 0) {
                button.disabled = true;
                try {
                    const result = await api(`/v1/admin/leaderboards?board=${encodeURIComponent(board.id)}&offset=${offset}`);
                    if (version !== loadVersion) return;
                    const table = node("table", "");
                    table.append(node("caption", `${board.name || board.id} · Всего результатов: ${result.total}`));
                    const head = node("thead", ""), headings = node("tr", "");
                    for (const title of ["Место", "Игрок / ID", "Результат", "Обновлён"]) { const th=node("th",title); th.scope="col"; headings.append(th); }
                    head.append(headings); table.append(head);
                    const body=node("tbody", "");
                    for (const score of result.rows || []) {
                        const line=node("tr", "");
                        for (const value of [score.rank, score.account_id || score.pid, score.display || String(score.score), formatDate(score.updated_at)]) line.append(node("td", value));
                        body.append(line);
                    }
                    table.append(body); detail.replaceChildren(table);
                    if (!result.rows?.length) detail.append(node("p", "Результатов пока нет."));
                    const controls=node("footer", "");
                    const prev=node("button", "Назад"), next=node("button", "Далее");
                    prev.disabled=offset===0; next.disabled=offset+result.limit>=result.total;
                    prev.addEventListener("click",run(()=>showScores(Math.max(0,offset-50))));
                    next.addEventListener("click",run(()=>showScores(offset+50)));
                    controls.append(prev,next); detail.append(controls);
                } finally { button.disabled=false; }
            }
            button.addEventListener("click", run(() => showScores()));
            card.append(detail);
            card.append(button); byId("results").append(card);
        }
        if (!data.boards?.length) byId("results").append(node("article", "Источник подключён. Таблиц результатов пока нет."));
        return;
    }
    if (["games", "rooms", "leaderboards", "diagnostics"].includes(section)) {
        const data = await api("/v1/admin/operations");
        if (version !== loadVersion) return;
        renderOperations(data);
        return;
    }
    const params = new URLSearchParams({page, q: query});
    if (section === "audit" && query) params.set("target",query);
    const path = `/v1/admin/panel/${section}?${params}`;
    const data = await api(path);
    if (version !== loadVersion) return;
    byId("results").replaceChildren(...(data.items.length ? data.items.map(render) : [node("p", "Нет записей.")]));
    byId("prev").disabled = page === 0;
    byId("next").disabled = !data.has_more;
    byId("page").textContent = `Страница ${page + 1}`;
    if (section === "users") schedulePlayerRefresh(path, version);
}

function schedulePlayerRefresh(path, version) {
    playersTimer = setTimeout(async () => {
        try {
            if (document.hidden) return;
            const {items} = await api(path);
            if (version !== loadVersion) return;
            const players = new Map(items.map((player) => [player.id, player]));
            for (const element of byId("results").querySelectorAll("[data-player-presence]")) {
                const player = players.get(element.dataset.playerPresence);
                if (player) {
                    showPlayerPresence(element, player);
                    showPlayerPlus(element.closest("article"), player.plus_badge);
                }
            }
        } catch {
            if (version === loadVersion && token) notice.textContent = "Статусы игроков не обновлены. Показаны последние полученные данные.";
        } finally {
            if (version === loadVersion && section === "users" && token) schedulePlayerRefresh(path, version);
        }
    }, 5000);
}

async function openSection(value, filter = "") {
    stopMonitor();
    section = value;
    byId("section-title").textContent = sections[section][0];
    byId("section-description").textContent = sections[section][1];
    page = 0;
    query = filter;
    byId("search").hidden = section !== "users";
    byId("search").elements.q.value = filter;
    byId("oauth").hidden = section !== "oauth";
    byId("news").hidden = section !== "news";
    byId("store-upload").hidden = section !== "store";
    byId("monitor").hidden = section !== "overview";
    byId("results").classList.toggle("users", section === "users");
    byId("prev").parentElement.hidden = ["overview", "games", "leaderboards", "diagnostics"].includes(section);
    editNews();
    byId("client-secret").textContent = "";
    byId("results").replaceChildren();
    byId("prev").disabled = true;
    byId("next").disabled = true;
    for (const button of document.querySelectorAll("[data-section]")) {
        button.setAttribute("aria-current", button.dataset.section === section ? "page" : "false");
    }
    await load();
    if (section === "overview" && value === "overview" && token && !monitorSession) startMonitor();
}

function renderOperations(data) {
    const results = byId("results");
    results.replaceChildren();
    function row(card, label, value, ready = false) {
        const line = node("div", ""); line.className = "service-row";
        const badge = node("span", value); badge.className = ready ? "badge" : "badge pending";
        line.append(node("span", label), badge); card.append(line);
    }
    if (section === "games") {
        const editor=node("article","");
        editor.append(node("h2","Редактор общего реестра"),node("p","Изменения применяются к Matching2 и Score с перезапуском адаптеров. Пустые passphrase существующих сервисов сохраняют текущие ключи."));
        const fetchRegistry=node("button","Загрузить реестр для редактирования");
        fetchRegistry.addEventListener("click",run(async()=>{
            fetchRegistry.disabled=true;
            try {
                const snapshot=await api("/v1/admin/game-registry");
                if(section!=="games"||!editor.isConnected)return;
                const form=node("form","");
                const label=node("label","Реестр JSON"),input=node("textarea","");
                input.value=JSON.stringify(snapshot.registry,null,2);input.rows=20;input.spellcheck=false;input.required=true;label.append(input);label.className="registry-json";
                form.append(label);control(form,"reason","Причина изменения");
                const submit=node("button","Применить реестр");submit.type="submit";form.append(submit);
                form.addEventListener("submit",run(async()=>{
                    const registry=JSON.parse(input.value);
                    if(!confirm("Применить реестр с перезапуском игровых адаптеров? Активные подключения могут прерваться. При ошибке будет запрошен откат."))return;
                    submit.disabled=true;
                    try {
                        await api("/v1/admin/game-registry","PUT",{expected_generation:snapshot.generation,reason:form.elements.reason.value,registry});
                        input.value="";await load();notice.textContent="Реестр применён. Операция записана в аудит.";
                    } finally {submit.disabled=false;}
                }));
                editor.querySelector("form")?.remove();editor.append(form);
            } finally {fetchRegistry.disabled=false;}
        }));editor.append(fetchRegistry);results.append(editor);
        for (const game of data.games) {
            const card = node("article", ""); card.append(node("h2", game.id));
            row(card, "Matching2", game.matching ? "Маршрут настроен" : "Maintenance", game.matching);
            row(card, "Score / Ranking", game.ranking ? "Маршрут настроен" : "Maintenance", game.ranking);
            row(card, "Проверка в игре", "Не подтверждена"); results.append(card);
            for(const [service,label,enabled] of [["matching","Matching2",game.matching_maintenance],["ranking","Ranking",game.ranking_maintenance]]) {
                row(card,`${label}: обслуживание`,enabled?"Включено":"Выключено",!enabled);
                const form=node("form","");control(form,"reason","Причина изменения");form.append(node("button",enabled?`Возобновить ${label}`:`Обслуживание ${label}`));
                form.addEventListener("submit",run(async()=>{
                    if(!confirm(`${enabled?"Возобновить выдачу маршрута":"Включить обслуживание"} ${label} для ${game.id}? Существующие матчи не завершаются этой операцией.`))return;
                    await api(`/v1/admin/games/${encodeURIComponent(game.id)}/maintenance`,"PATCH",{service,enabled:!enabled,reason:form.elements.reason.value});await load();
                }));card.append(form);
            }
        }
        if (!data.games.length) results.append(node("article", "В эффективном реестре нет игр. Добавьте игры в общую конфигурацию сервисов."));
    } else if (section === "diagnostics") {
        const card = node("article", ""); card.append(node("h2", "Инфраструктура"));
        row(card, "PostgreSQL", "Запрос выполнен", true);
        row(card, "XMPP", data.xmpp_configured ? "Настроен · доступность не проверена" : "Не настроен");
        row(card, "Matching2", data.matching_host ? `${data.matching_host}:${data.matching_port}` : "Маршрут отсутствует");
        row(card, "Ranking", data.ranking_host || "Маршрут отсутствует");
        row(card, "Коммит", data.build.revision);
        row(card, "Платформа", `${data.build.platform} · ${data.build.go}`);
        card.append(node("p", `Снимок конфигурации: ${formatDate(data.sampled_at)}${data.build.modified ? " · сборка с локальными изменениями" : ""}`)); results.append(card);
        const probe=node("button","Проверить TCP-доступность сервисов");
        probe.addEventListener("click",run(async()=>{
            probe.disabled=true;
            try {
                const result=await api("/v1/admin/service-probes");
                for(const [name,state] of Object.entries(result.checks)) row(card,name,state==="tcp_connected"?"TCP подключён":state==="not_configured"?"Не настроен":"TCP недоступен",state==="tcp_connected");
                 for(const [name,state] of Object.entries(result.application_checks || {})) row(card,name,state,state==="HTTP 200");
                 for(const [name,state] of Object.entries(result.protocol_checks || {})) row(card,`${name}: протокол`,state,state==="stream_features_verified_auth_not_tested");
                card.append(node("p","TCP-подключение и HTTP readiness не подтверждают работу игрового протокола."));
            } finally { probe.disabled=false; }
        }));card.append(probe);
        const errors=node("article","");errors.append(node("h2","Последние ошибки HTTP"),node("p","До 100 событий с запуска процесса. Параметры запросов и токены не сохраняются."));
        for(const error of (data.recent_errors||[]).slice().reverse())errors.append(node("p",`${formatDate(error.at)} · ${error.status} · ${error.route} · ${error.duration_ms} мс`));
        if(!data.recent_errors?.length)errors.append(node("p","Ошибки не зарегистрированы."));results.append(errors);
    } else {
        const card = node("article", ""); card.className = "empty-state";
        const label = node("span", "ИСТОЧНИК ДАННЫХ НЕ ПОДКЛЮЧЁН"); label.className="eyebrow";
        card.append(label, node("h2", section === "rooms" ? "Комнаты пока недоступны для просмотра" : "Таблицы пока недоступны для просмотра"), node("p", "Сервис работает отдельно от панели. Нужен авторизованный административный API. Отсутствие данных здесь не означает, что записей нет.")); results.append(card);
    }
}

byId("refresh").addEventListener("click", run(load));

function stopMonitor() {
    if (monitorSession) clearTimeout(monitorSession.timer);
    monitorSession = undefined;
}

function drawTrend(id, points) {
    let path = "";
    let continuation = false;
    points.forEach((percent, index) => {
        if (percent === null) {
            continuation = false;
            return;
        }
        const x = (60 - points.length + index) * 360 / 59;
        const y = 95 - percent * .94;
        path += continuation ? `L${x},${y}` : `M${x},${y}h.01`;
        continuation = true;
    });
    byId(id).setAttribute("d", path);
}

function startMonitor() {
    const session = {cpu: [], memory: []};
    monitorSession = session;
    byId("metrics-status").textContent = "Подключение…";
    byId("cpu-value").textContent = byId("memory-value").textContent = "—";
    drawTrend("cpu-graph", []);
    drawTrend("memory-graph", []);
    const gib = (bytes) => (bytes / 2 ** 30).toLocaleString("ru-RU", {maximumFractionDigits: 2});
    async function sample() {
        try {
            const data = await api("/v1/admin/metrics");
            if (monitorSession !== session) return;
            const {cpu_percent: usage, memory} = data;
            byId("live-presence").textContent = data.presence ? `Подключённые аккаунты: ${data.presence.connected_accounts} · В игре: ${data.presence.in_game}` : "Статусы подключений недоступны";
            byId("live-presence").textContent += ` · Комнаты: ${data.rooms ?? "источник недоступен"}`;
            byId("cpu-value").textContent = Number.isFinite(usage) ? `${usage.toLocaleString("ru-RU", {maximumFractionDigits: 1})} %` : "Недоступно";
            byId("memory-value").textContent = memory ? `${gib(memory.available_bytes)} из ${gib(memory.total_bytes)} ГиБ` : "Недоступно";
            byId("disk-value").textContent = data.disk ? `${gib(data.disk.available_bytes)} / ${gib(data.disk.total_bytes)} ГиБ` : "Недоступно";
            byId("errors-value").textContent = data.http ? `${data.http.client_errors} / ${data.http.server_errors}` : "Недоступно";
            byId("metrics-status").textContent = Number.isFinite(usage) || memory ? `Хост · последние 60 замеров · ${formatDate(data.sampled_at)}` : "Метрики хоста недоступны.";
            session.cpu = [...session.cpu, Number.isFinite(usage) ? usage : null].slice(-60);
            session.memory = [...session.memory, memory ? memory.available_bytes * 100 / memory.total_bytes : null].slice(-60);
            drawTrend("cpu-graph", session.cpu);
            drawTrend("memory-graph", session.memory);
        } catch {
            if (monitorSession === session) {
                session.cpu = [...session.cpu, null].slice(-60);
                session.memory = [...session.memory, null].slice(-60);
                drawTrend("cpu-graph", session.cpu);
                drawTrend("memory-graph", session.memory);
                byId("cpu-value").textContent = byId("memory-value").textContent = "—";
                byId("metrics-status").textContent = "Не удалось обновить метрики. Повтор через 5 секунд.";
            }
        } finally {
            if (monitorSession === session) session.timer = setTimeout(sample, 5000);
        }
    }
    sample();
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
byId("store-upload").addEventListener("submit", run(async (event) => {
    const form = event.currentTarget;
    const fields = form.elements;
    const file = fields.package.files[0];
    if (!file || !file.name.toLowerCase().endsWith(".pkg") || file.size > 16 * 1024 ** 3) {
        throw new Error("Выберите файл .pkg размером до 16 ГиБ.");
    }
    const metadata = new URLSearchParams({title: fields.title.value, category: fields.category.value, description: fields.description.value});
    const button = form.querySelector("button");
    button.disabled = true;
    button.textContent = "Загрузка…";
    const requestToken = token;
    try {
        await api(`/v1/admin/store/packages?${metadata}`, "POST", file);
        if (requestToken === token && section === "store") {
            form.reset();
            page = 0;
            await load();
            notice.textContent = "Пакет сохранён в черновики.";
        }
    } finally {
        button.disabled = false;
        button.textContent = "Загрузить в черновики";
    }
}));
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
