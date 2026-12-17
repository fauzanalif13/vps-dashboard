import { h, clear, icon, btn, iconBtn, api, toast, fail, confirmDialog, seg, empty, loading, ago, can } from '../ui.js';
import { t, titleParts } from '../i18n.js';

// ============================================================================
// Halaman AI Assistant: chat dengan model AI router VPS (tool calling untuk
// CRUD Notifikasi/WhatsApp, Google Drive/Calendar/Maps), menautkan akun
// Google lewat OAuth, dan pengaturan.
// ============================================================================

const WA_LABEL = {
  connected: 'Tersambung', qr: 'Menunggu QR', starting: 'Menyiapkan…',
  stopped: 'Belum tersambung', failed: 'Gagal', unreachable: 'Gateway tidak terjangkau', disabled: 'Belum dikonfigurasi',
};
const WA_DOT = { connected: 'ok', qr: 'warn', starting: 'warn', stopped: 'bad', failed: 'bad', unreachable: 'bad', disabled: 'bad' };

function waBadge(wa) {
  const st = (wa && wa.state) || '';
  return h('span', { class: 'badge ' + (st === 'connected' ? 'ok' : st === 'qr' || st === 'starting' ? 'warn' : 'bad') },
    h('span', { class: 'dot ' + (WA_DOT[st] || '') }), t(WA_LABEL[st] || st || 'Belum tersambung'));
}

function section(title, desc, ...kids) {
  return h('div', { class: 'card stack', style: { gap: '14px' } },
    h('div', null, h('h2', null, title), desc && h('p', { class: 'muted', style: { margin: '6px 0 0' } }, desc)), ...kids);
}

export default function assistantPage(el, ctx) {
  if (!can(ctx.user, 'admin')) {
    el.append(empty(t('Hanya admin'), t('AI Assistant hanya untuk admin.')));
    return;
  }
  const TABS = [
    ['chat', 'Chat'],
    ['google', 'Akun Google'],
    ['mcp', 'Integrasi MCP'],
    ['pengaturan', 'Pengaturan'],
  ];
  let tab = ctx.route.rest[0] || 'chat';
  if (!TABS.find((x) => x[0] === tab)) tab = 'chat';
  const [a, b] = titleParts(t('AI |Assistant.'));
  const body = h('div');
  el.append(
    h('div', { class: 'head' },
      h('h1', { class: 'display md' }, a, h('em', null, b)),
      h('div', { class: 'chips' }, seg(TABS.map((x) => [x[0], t(x[1])]), tab, (k) => ctx.go('#/assistant/' + k)))),
    h('p', { class: 'sub' }, t('Asisten AI yang terhubung ke model AI router VPS, Notifikasi WhatsApp, akun Google (Drive, Calendar, Maps), dan MCP (Linear, Notion, Canva). Semua bisa dikelola lewat chat.')),
    body);
  if (tab === 'chat') return chatView(body, ctx);
  if (tab === 'google') return googleView(body, ctx);
  if (tab === 'mcp') return mcpView(body, ctx);
  return settingsView(body, ctx);
}

// ============================================================================
// Chat
// ============================================================================

function chatBubble(m) {
  const user = m.role !== 'assistant';
  const cls = 'ai-msg ' + (user ? 'user' : 'assistant') + (m.error ? ' error' : '');
  const wrap = h('div', { class: cls });
  const meta = [];
  if (user) {
    meta.push(t('Kamu'));
  } else {
    meta.push(t('AI Assistant'));
    if (m.model) meta.push(m.model);
    if (m.source === 'wa') meta.push('WhatsApp');
  }
  wrap.append(h('div', { class: 'ai-meta' }, meta.join(' · ')));
  if (Array.isArray(m.tools) && m.tools.length) {
    wrap.append(h('div', { class: 'ai-tools' }, m.tools.map((ev) => h('span', {
      class: 'ai-tool ' + (ev.ok ? 'ok' : 'fail'),
      title: ev.error || ev.summary || ev.name,
    }, icon(ev.ok ? 'check' : 'close', 12), ev.summary || ev.name))));
  }
  wrap.append(h('div', { class: 'ai-bubble' }, m.text || m.error || '…'));
  return wrap;
}

function chatView(el, ctx) {
  let stopped = false;
  let config = null;
  let chats = [];
  let activeId = ctx.route.query.get('chat') || '';
  let chat = null;
  let busy = false;

  const layout = h('div', { class: 'notify-split' });
  const side = h('div', { class: 'card stack', style: { gap: '12px' } });
  const main = h('div', { class: 'card stack', style: { gap: '12px' } });
  const header = h('div', { class: 'cardhead', style: { marginBottom: '0' } });
  const msgBox = h('div', { class: 'ai-chatbox' });
  const input = h('textarea', { class: 'field', style: { minHeight: '76px' }, placeholder: t('Tulis pesan… (Enter kirim, Shift+Enter baris baru)') });
  const sendBtn = btn(t('Kirim'), { kind: 'primary', icon: 'arrow', onclick: () => send() });
  const clearBtn = btn(t('Kosongkan pesan'), { icon: 'trash', sm: true, onclick: async () => {
    if (!activeId || busy) return;
    if (!await confirmDialog({ title: t('Kosongkan percakapan ini?'), text: t('Semua pesan di percakapan ini akan dihapus.'), ok: t('Kosongkan'), danger: true })) return;
    try {
      await api('/api/assistant/chat/clear', { method: 'POST', body: { id: activeId } });
      if (chat) chat.messages = [];
      drawMessages(false);
      await loadChats();
    } catch (e) { fail(e); }
  } });
  const form = h('div', { class: 'stack', style: { gap: '8px' } },
    h('div', { class: 'ai-inputrow' }, input, sendBtn),
    h('div', { class: 'row wrap', style: { gap: '8px', alignItems: 'center' } },
      h('span', { class: 'muted', style: { fontSize: '11.5px' } }, t('Memakai model AI router VPS; aksi nyata dijalankan lewat tool dan tampil di percakapan.')),
      h('span', { class: 'grow' }), clearBtn));
  main.append(header, msgBox, form);
  layout.append(side, main);
  el.append(layout);

  const drawSide = () => {
    clear(side);
    side.append(
      h('div', { class: 'cardhead', style: { paddingBottom: '10px', marginBottom: '0' } },
        h('h2', { class: 'grow', style: { fontSize: '17px' } }, t('Percakapan')),
        btn(t('Baru'), { kind: 'primary', icon: 'plus', sm: true, onclick: newChat })),
      !chats.length
        ? h('p', { class: 'muted', style: { margin: 0, fontSize: '13px' } }, t('Belum ada percakapan.'))
        : h('div', { class: 'ai-chatlist' }, chats.map((c) => {
          const pick = h('button', {
            type: 'button', class: 'btn sm pick' + (c.id === activeId ? ' on' : ''),
            onclick: () => openChat(c.id),
          },
          h('div', { class: 'ttl' },
            h('b', null, c.title || t('Percakapan baru')),
            h('span', { class: 'muted' }, (c.source === 'wa' ? 'WhatsApp · ' : '') + t('{n} pesan', { n: c.count }) + ' · ' + ago(c.updated * 1000))));
          const del = iconBtn('trash', t('Hapus percakapan'), async (ev) => {
            ev.stopPropagation();
            if (!await confirmDialog({ title: t('Hapus percakapan?'), text: t('Seluruh pesan di percakapan ini akan dihapus permanen.'), ok: t('Hapus'), danger: true })) return;
            try {
              await api('/api/assistant/chats/delete', { method: 'POST', body: { id: c.id } });
              if (activeId === c.id) { activeId = ''; chat = null; }
              await loadChats();
              if (!activeId) await openLatest();
            } catch (e) { fail(e); }
          }, { sm: true });
          return h('div', { class: 'ai-chatitem' }, pick, del);
        })));
  };

  const drawHeader = () => {
    clear(header);
    const wa = (config && config.wa) || {};
    const model = (config && (config.settings.model || config.routerModel)) || 'deepseek/deepseek-flash';
    const title = chat && chat.title ? chat.title : (chat && chat.source === 'wa' ? t('Chat WhatsApp') : t('Percakapan baru'));
    const waCls = wa.state === 'connected' ? 'ok' : wa.state === 'qr' || wa.state === 'starting' ? 'warn' : 'bad';
    header.append(
      h('div', { class: 'grow', style: { minWidth: 0 } },
        h('h2', { style: { fontSize: '17px', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' } }, title),
        h('div', { class: 'muted', style: { fontSize: '12px', marginTop: '3px' } },
          t('Model: {m}', { m: model }) + (config ? ' · ' + t('{n} tool', { n: config.toolCount }) : ''))),
      h('a', { class: 'badge ' + waCls, href: '#/notify/whatsapp', title: t('Sesi WhatsApp bersama dengan Notifikasi') },
        h('span', { class: 'dot ' + (WA_DOT[wa.state] || '') }), t(WA_LABEL[wa.state] || wa.state || 'WhatsApp')),
      btn(t('Akun Google'), { sm: true, icon: 'link', onclick: () => ctx.go('#/assistant/google') }));
  };

  const drawMessages = (pending) => {
    clear(msgBox);
    const msgs = chat && Array.isArray(chat.messages) ? chat.messages : [];
    if (!msgs.length && !pending) {
      msgBox.append(h('div', { class: 'muted', style: { margin: 'auto', textAlign: 'center', fontSize: '13px', lineHeight: 1.7, padding: '18px' } },
        t('Mulai dengan menanyakan sesuatu, misalnya "buat acara rapat besok jam 9 di Calendar" atau "tambah penerima notifikasi 0812…".')));
      return;
    }
    for (const m of msgs) msgBox.append(chatBubble(m));
    if (pending) msgBox.append(h('div', { class: 'ai-typing' }, t('AI Assistant sedang berpikir dan menjalankan tool…')));
    msgBox.scrollTop = msgBox.scrollHeight;
  };

  const loadChats = async () => {
    try {
      const r = await api('/api/assistant/chats');
      chats = r.chats || [];
      drawSide();
    } catch (e) { fail(e); }
  };

  const openLatest = async () => {
    if (!chats.length) { activeId = ''; chat = null; drawSide(); drawHeader(); drawMessages(false); return; }
    activeId = chats[0].id;
    try {
      const r = await api('/api/assistant/chat?id=' + encodeURIComponent(activeId));
      chat = r.chat;
    } catch (e) { chat = null; }
    drawSide(); drawHeader(); drawMessages(false);
  };

  const openChat = async (id) => {
    if (busy) return;
    try {
      const r = await api('/api/assistant/chat?id=' + encodeURIComponent(id));
      activeId = id;
      chat = r.chat;
      drawSide(); drawHeader(); drawMessages(false);
    } catch (e) { fail(e); }
  };

  const newChat = () => {
    if (busy) return;
    activeId = '';
    chat = null;
    drawSide(); drawHeader(); drawMessages(false);
    input.focus();
  };

  const send = async () => {
    const text = input.value.trim();
    if (!text || busy) return;
    busy = true;
    sendBtn.disabled = true;
    input.value = '';
    const optimistic = { ts: Math.floor(Date.now() / 1000), role: 'user', text, source: 'web' };
    if (!chat) chat = { id: activeId, title: '', messages: [] };
    chat.messages = [...(chat.messages || []), optimistic];
    drawMessages(true);
    try {
      const res = await api('/api/assistant/chat', { method: 'POST', body: { chatId: activeId, text } });
      if (res.chatId) activeId = res.chatId;
      if (res.chat) chat = res.chat;
      if (res.error) toast(res.error, true);
      drawMessages(false);
      drawHeader();
      await loadChats();
    } catch (e) {
      fail(e);
      if (chat) chat.messages = (chat.messages || []).filter((m) => m !== optimistic);
      drawMessages(false);
    } finally {
      busy = false;
      sendBtn.disabled = false;
      input.focus();
    }
  };
  input.onkeydown = (ev) => {
    if (ev.key === 'Enter' && !ev.shiftKey) { ev.preventDefault(); send(); }
  };

  const init = async () => {
    clear(msgBox, loading());
    try {
      config = await api('/api/assistant/config');
      chats = config.chats || [];
      if (activeId) {
        try {
          const r = await api('/api/assistant/chat?id=' + encodeURIComponent(activeId));
          chat = r.chat;
        } catch { activeId = ''; }
      }
      if (!activeId && chats.length) {
        activeId = chats[0].id;
        try {
          const r = await api('/api/assistant/chat?id=' + encodeURIComponent(activeId));
          chat = r.chat;
        } catch { chat = null; }
      }
    } catch (e) {
      clear(msgBox, h('div', { class: 'notice bad' }, e.message));
      return;
    }
    if (stopped) return;
    drawSide(); drawHeader(); drawMessages(false);
    input.focus();
  };
  init();
  return () => { stopped = true; };
}

// ============================================================================
// Akun Google
// ============================================================================

function googleView(el, ctx) {
  let stopped = false;
  const wrap = h('div', { class: 'stack', style: { gap: '20px' } });
  el.append(wrap);
  const connected = ctx.route.query.get('connected');

  const load = async (justConnected) => {
    let cfg;
    try { cfg = await api('/api/assistant/config'); } catch (e) { clear(wrap, h('div', { class: 'notice bad' }, e.message)); return; }
    if (stopped) return;
    const s = cfg.settings || {};
    const accs = cfg.accounts || [];
    const wa = cfg.wa || {};
    const oauthReady = !!(s.googleClientId && s.hasGoogleClientSecret);

    const hint = h('input', { class: 'field', placeholder: t('Email Google (opsional)'), autocomplete: 'off', spellcheck: 'false' });
    const connectBtn = btn(t('Tautkan akun Google'), { kind: 'primary', icon: 'link', disabled: !oauthReady, onclick: async () => {
      connectBtn.disabled = true;
      try {
        const r = await api('/api/assistant/google/connect', { method: 'POST', body: { loginHint: hint.value.trim() } });
        if (r.url) location.href = r.url;
        else connectBtn.disabled = false;
      } catch (e) { fail(e); connectBtn.disabled = false; }
    } });
    const redirectBox = h('input', { class: 'field mono', readonly: true, value: cfg.redirectUri || '', onclick: (ev) => ev.target.select() });

    const accountsCard = h('div', { class: 'card stack', style: { gap: '14px' } },
      h('div', { class: 'cardhead', style: { marginBottom: 0 } },
        h('h2', { class: 'grow' }, t('Akun Google tertaut')),
        h('span', { class: 'badge' + (accs.length ? ' ok' : '') }, t('{n} akun', { n: accs.length }))),
      h('p', { class: 'muted', style: { margin: 0, lineHeight: 1.6, fontSize: '13px' } }, t('Akun yang ditautkan memberi AI Assistant akses Google Drive dan Google Calendar. Anda bisa menautkan lebih dari satu akun Google.')),
      !oauthReady && h('div', { class: 'notice' }, t('Google Client ID dan Client Secret belum diisi. Buat OAuth Client (Web application) di Google Cloud Console, lalu isi di tab Pengaturan bersama Redirect URI di bawah.')),
      oauthReady && h('div', { class: 'stack', style: { gap: '10px' } },
        h('label', { class: 'lbl' }, t('Redirect URI (daftarkan persis di Google Cloud Console)'), redirectBox,
          h('span', { class: 'hint' }, t('Google Cloud Console › APIs & Services › Credentials › OAuth 2.0 Client (Web application) › Authorized redirect URIs.'))),
        h('label', { class: 'lbl' }, t('Pilih akun (opsional)'), hint, h('span', { class: 'hint' }, t('Biarkan kosong untuk memilih akun mana saja saat login Google.'))),
        h('div', null, connectBtn)),
      !accs.length
        ? empty(t('Belum ada akun Google tertaut'), t('Tekan "Tautkan akun Google" untuk memberi izin Drive dan Calendar.'))
        : h('div', { class: 'stack', style: { gap: '10px' } }, accs.map((a) => {
          const scopeChips = (a.scopes || []).filter((x) => x.includes('drive') || x.includes('calendar') || x === 'openid' || x === 'email' || x === 'profile').map((x) => {
            const label = x.includes('drive') ? 'Google Drive' : x.includes('calendar') ? 'Google Calendar' : x;
            return h('span', { class: 'chip', title: x }, label);
          });
          const disconnect = btn(t('Putuskan'), { kind: 'danger', sm: true, onclick: async () => {
            if (!await confirmDialog({ title: t('Putuskan akun {email}?', { email: a.email || a.id }), text: t('Izin Google untuk akun ini akan dicabut dan AI Assistant tidak bisa mengakses Drive/Calendar-nya lagi.'), ok: t('Putuskan'), danger: true })) return;
            try {
              await api('/api/assistant/google/disconnect', { method: 'POST', body: { id: a.id } });
              toast(t('Akun Google diputus.'));
              await load(false);
            } catch (e) { fail(e); }
          } });
          return h('div', { class: 'card', style: { background: 'var(--card2)', padding: '14px 16px', borderRadius: '16px' } },
            h('div', { class: 'row wrap', style: { gap: '10px', alignItems: 'center' } },
              h('span', { class: 'avatar' }, (a.email || 'G').slice(0, 1).toUpperCase()),
              h('div', { class: 'grow', style: { minWidth: 0 } },
                h('b', null, a.email || a.id), a.name && a.name !== a.email ? h('span', { class: 'muted' }, ' · ' + a.name) : null,
                h('div', { class: 'faint', style: { fontSize: '11.5px', marginTop: '2px' } }, t('Ditautkan {x}', { x: ago(a.connectedAt * 1000) }))),
              disconnect),
            scopeChips.length > 0 && h('div', { class: 'row wrap', style: { gap: '6px', marginTop: '8px' } }, scopeChips));
        })));

    const mapsCard = h('div', { class: 'card stack', style: { gap: '10px' } },
      h('div', { class: 'row wrap' }, h('h2', { class: 'grow' }, t('Google Maps')), h('span', { class: 'badge ' + (s.hasMapsApiKey ? 'ok' : 'warn') }, s.hasMapsApiKey ? t('API key tersimpan') : t('Belum diisi'))),
      h('p', { class: 'muted', style: { margin: 0, lineHeight: 1.6, fontSize: '13px' } }, t('Google Maps memakai API key (bukan OAuth). Aktifkan Geocoding API, Places API, dan Directions API di Google Cloud Console, lalu simpan API key-nya di tab Pengaturan.')),
      h('div', null, btn(t('Atur API key di Pengaturan'), { sm: true, icon: 'settings', onclick: () => ctx.go('#/assistant/pengaturan') })));

    const waCard = h('div', { class: 'card stack', style: { gap: '10px' } },
      h('div', { class: 'row wrap' }, h('h2', { class: 'grow' }, t('Sesi WhatsApp (Notifikasi)')), waBadge(wa)),
      h('p', { class: 'muted', style: { margin: 0, lineHeight: 1.6, fontSize: '13px' } }, t('AI Assistant memakai sesi WhatsApp yang sama dengan Notifikasi: untuk mengirim pesan via tool dan menerima perintah lewat chat WA dengan awalan /ai. Satu login WhatsApp untuk semua fitur.')),
      wa.state === 'connected'
        ? h('div', { class: 'muted', style: { fontSize: '13px' } }, t('Nomor: +') + (wa.phone || '—') + (wa.pushName ? ' · ' + wa.pushName : ''))
        : h('div', { class: 'notice' }, t('WhatsApp belum tersambung. Buka Notifikasi › WhatsApp untuk menautkan nomor.')),
      h('div', { class: 'row wrap' },
        btn(t('Kelola WhatsApp'), { sm: true, icon: 'bell', onclick: () => ctx.go('#/notify/whatsapp') }),
        h('span', { class: 'chip mono' }, 'WA /ai <pesan>')));

    clear(wrap, accountsCard, h('div', { class: 'grid g2', style: { alignItems: 'start' } }, mapsCard, waCard));
    if (justConnected) {
      toast(t('Akun Google berhasil ditautkan.'));
      try { history.replaceState(null, '', '#/assistant/google'); } catch { /* ignore */ }
    }
  };
  load(connected === '1');
  return () => { stopped = true; };
}

// ============================================================================
// Integrasi MCP (Linear, Notion, Canva)
// ============================================================================

function mcpView(el, ctx) {
  let stopped = false;
  const wrap = h('div', { class: 'stack', style: { gap: '20px' } });
  el.append(wrap);
  const connected = ctx.route.query.get('connected');

  const cardFor = (m, reload) => {
    const ok = m.connected && !m.lastError;
    const badge = h('span', { class: 'badge ' + (ok ? 'ok' : 'warn') },
      h('span', { class: 'dot ' + (ok ? 'ok' : 'warn') }),
      ok ? t('Terhubung') : (m.connected ? t('Ada galat') : t('Belum terhubung')));

    const oauthBtn = btn(m.connected ? t('Hubungkan ulang (OAuth)') : t('Hubungkan (OAuth)'), {
      kind: 'primary', icon: 'link', onclick: async (ev) => {
        const b = ev.currentTarget;
        b.disabled = true;
        try {
          const r = await api('/api/assistant/mcp/connect', { method: 'POST', body: { id: m.id, authMode: 'oauth' } });
          if (r.url) location.href = r.url; else b.disabled = false;
        } catch (e) { fail(e); b.disabled = false; }
      },
    });
    const tokenInput = h('input', { class: 'field mono', type: 'password', autocomplete: 'off', placeholder: t('Token / API key (Bearer)') });
    const tokenBtn = btn(t('Simpan token'), { sm: true, icon: 'check', onclick: async () => {
      const token = tokenInput.value.trim();
      if (!token) return;
      tokenBtn.disabled = true;
      try {
        await api('/api/assistant/mcp/connect', { method: 'POST', body: { id: m.id, authMode: 'token', token } });
        toast(t('Token {name} tersimpan.', { name: m.name }));
        await reload();
      } catch (e) { fail(e); await reload(); } finally { tokenBtn.disabled = false; }
    } });
    const refreshBtn = btn(t('Segarkan tool'), { sm: true, icon: 'refresh', disabled: !m.connected, onclick: async () => {
      refreshBtn.disabled = true;
      try {
        const r = await api('/api/assistant/mcp/refresh', { method: 'POST', body: { id: m.id } });
        toast(t('{n} tool dimuat dari {name}.', { n: r.toolCount ?? 0, name: m.name }));
        await reload();
      } catch (e) { fail(e); await reload(); } finally { refreshBtn.disabled = false; }
    } });
    const toggleBtn = btn(m.enabled ? t('Nonaktifkan') : t('Aktifkan'), { sm: true, onclick: async () => {
      try {
        await api('/api/assistant/mcp/toggle', { method: 'POST', body: { id: m.id, enabled: !m.enabled } });
        await reload();
      } catch (e) { fail(e); }
    } });
    const disconnectBtn = btn(t('Putuskan'), { kind: 'danger', sm: true, disabled: !m.connected, onclick: async () => {
      if (!await confirmDialog({ title: t('Putuskan {name}?', { name: m.name }), text: t('Token dan daftar tool MCP untuk layanan ini akan dihapus dari AI Assistant.'), ok: t('Putuskan'), danger: true })) return;
      try {
        await api('/api/assistant/mcp/disconnect', { method: 'POST', body: { id: m.id } });
        toast(t('{name} diputus.', { name: m.name }));
        await reload();
      } catch (e) { fail(e); }
    } });

    const tools = Array.isArray(m.tools) ? m.tools : [];
    return h('div', { class: 'card stack', style: { gap: '12px' } },
      h('div', { class: 'row wrap', style: { gap: '10px', alignItems: 'center' } },
        h('div', { class: 'grow', style: { minWidth: 0 } },
          h('div', { class: 'row wrap', style: { gap: '8px', alignItems: 'center' } },
            h('h2', { style: { margin: 0 } }, m.name), badge,
            h('span', { class: 'badge' + (m.enabled ? ' ok' : '') }, m.enabled ? t('Aktif') : t('Nonaktif')),
            h('span', { class: 'chip mono' }, t('{n} tool', { n: m.toolCount || 0 }))),
          m.description && h('p', { class: 'muted', style: { margin: '4px 0 0', fontSize: '13px' } }, m.description),
          h('div', { class: 'faint mono', style: { fontSize: '11.5px', marginTop: '3px' } }, m.url)),
        h('div', { class: 'row wrap', style: { gap: '8px' } }, oauthBtn, refreshBtn, toggleBtn, disconnectBtn)),
      m.lastError && h('div', { class: 'notice bad' }, m.lastError),
      m.connected && h('div', { class: 'muted', style: { fontSize: '12px' } },
        (m.toolsAt ? t('Tool diperbarui {x}', { x: ago(m.toolsAt * 1000) }) : '') +
        (m.toolsAt && m.connectedAt ? ' · ' : '') +
        (m.connectedAt ? t('Dihubungkan {x}', { x: ago(m.connectedAt * 1000) }) : '')),
      tools.length > 0 && h('details', null,
        h('summary', { class: 'muted', style: { cursor: 'pointer', fontSize: '13px' } }, t('Lihat {n} tool', { n: tools.length })),
        h('div', { class: 'row wrap', style: { gap: '6px', marginTop: '8px' } }, tools.map((n) => h('span', { class: 'chip mono', title: n }, n)))),
      h('details', null,
        h('summary', { class: 'muted', style: { cursor: 'pointer', fontSize: '13px' } }, t('Pakai token / API key (Bearer)')),
        h('div', { class: 'stack', style: { gap: '8px', marginTop: '8px' } },
          tokenInput,
          h('div', { class: 'row wrap', style: { gap: '8px', alignItems: 'center' } }, tokenBtn,
            h('span', { class: 'hint' }, t('Token disimpan di server dan tidak pernah dikirim ke browser. Berguna bila server MCP menerima personal API key.'))))));
  };

  const load = async (justConnected) => {
    let cfg;
    try { cfg = await api('/api/assistant/config'); } catch (e) { clear(wrap, h('div', { class: 'notice bad' }, e.message)); return; }
    if (stopped) return;
    const servers = cfg.mcpServers || [];
    clear(wrap,
      h('div', { class: 'card stack', style: { gap: '10px' } },
        h('h2', null, t('Integrasi MCP')),
        h('p', { class: 'muted', style: { margin: 0, lineHeight: 1.6, fontSize: '13px' } },
          t('Hubungkan Linear, Notion, dan Canva lewat server MCP resmi (Streamable HTTP). Setelah terhubung, tool dari tiap layanan otomatis tersedia di chat AI Assistant dengan nama mcp_<server>_<tool>. OAuth membutuhkan URL publik HTTPS di tab Pengaturan.'))),
      ...servers.map((m) => cardFor(m, () => load(false))));
    if (justConnected) {
      toast(t('Integrasi MCP berhasil dihubungkan.'));
      try { history.replaceState(null, '', '#/assistant/mcp'); } catch { /* ignore */ }
    }
  };
  load(connected === '1');
  return () => { stopped = true; };
}

// ============================================================================
// Pengaturan
// ============================================================================

function settingsView(el, ctx) {
  let stopped = false;
  const wrap = h('div', { class: 'stack', style: { gap: '20px' } });
  el.append(wrap);

  const load = async () => {
    let cfg;
    try { cfg = await api('/api/assistant/config'); } catch (e) { clear(wrap, h('div', { class: 'notice bad' }, e.message)); return; }
    if (stopped) return;
    const s = cfg.settings || {};

    const modelInput = h('input', { class: 'field', value: s.model || '', placeholder: t('Kosongkan = ikuti model router'), spellcheck: 'false' });
    modelInput.setAttribute('list', 'assistant-model-list');
    const modelList = h('datalist', { id: 'assistant-model-list' });
    if (cfg.routerModel) modelInput.placeholder = t('Kosongkan = ikuti model router') + ' (' + cfg.routerModel + ')';
    api('/api/router/models').then((m) => {
      for (const p of (m.providers || [])) for (const id of (p.models || [])) modelList.append(h('option', { value: id }));
    }).catch(() => {});

    const maxSteps = h('input', { class: 'field', type: 'number', min: '1', max: '16', value: s.maxSteps ?? 8 });
    const temp = h('input', { class: 'field', type: 'number', step: '0.1', min: '0', max: '1.5', value: s.temperature ?? 0.2 });
    const hist = h('input', { class: 'field', type: 'number', min: '0', max: '40', value: s.historyTurns ?? 16 });
    const prompt = h('textarea', { class: 'field', style: { minHeight: '130px' } });
    prompt.value = s.systemPrompt || '';
    const publicUrl = h('input', { class: 'field mono', value: s.publicUrl || '', placeholder: 'https://host.tailnet.ts.net:8443', spellcheck: 'false' });
    const redirectShow = h('input', { class: 'field mono', readonly: true, onclick: (ev) => ev.target.select() });
    const syncRedirect = () => {
      const base = publicUrl.value.trim().replace(/\/+$/, '');
      redirectShow.value = base ? base + '/api/assistant/google/callback' : (cfg.redirectUri || '');
    };
    publicUrl.oninput = syncRedirect;
    syncRedirect();

    const clientId = h('input', { class: 'field', value: s.googleClientId || '', spellcheck: 'false', autocomplete: 'off' });
    const clientSecret = h('input', { class: 'field', type: 'password', autocomplete: 'new-password', placeholder: s.hasGoogleClientSecret ? t('•••• tersimpan — kosongkan untuk tetap') : t('Client Secret dari Google Cloud Console') });
    const clearSecret = h('input', { type: 'checkbox' });
    const mapsKey = h('input', { class: 'field', type: 'password', autocomplete: 'off', placeholder: s.hasMapsApiKey ? t('•••• tersimpan — kosongkan untuk tetap') : t('API key Google Maps Platform') });
    const clearMaps = h('input', { type: 'checkbox' });

    const save = async (ev) => {
      const button = ev && ev.currentTarget;
      if (button) button.disabled = true;
      try {
        const body = {
          model: modelInput.value.trim(),
          systemPrompt: prompt.value,
          publicUrl: publicUrl.value.trim(),
          googleClientId: clientId.value.trim(),
          googleClientSecret: clientSecret.value,
          mapsApiKey: mapsKey.value,
          maxSteps: +maxSteps.value,
          temperature: +temp.value,
          historyTurns: +hist.value,
          clearGoogleClientSecret: clearSecret.checked,
          clearMapsApiKey: clearMaps.checked,
        };
        await api('/api/assistant/settings', { method: 'POST', body });
        toast(t('Pengaturan AI Assistant disimpan.'));
        await load();
      } catch (e) { fail(e); } finally { if (button) button.disabled = false; }
    };
    const saveBtn = btn(t('Simpan pengaturan'), { kind: 'primary', icon: 'check', onclick: save });

    clear(wrap,
      section(t('Model & percakapan'), t('AI Assistant memakai AI Router (OmniRoute) dengan API key yang sama seperti Claude Code. Kosongkan model untuk mengikuti model router aktif.'),
        h('div', { class: 'grid g2' },
          h('label', { class: 'lbl' }, t('Model AI'), modelInput, modelList),
          h('label', { class: 'lbl' }, t('Batas langkah tool'), maxSteps, h('span', { class: 'hint' }, t('Maksimal pemanggilan model per pesan (1–16).'))),
          h('label', { class: 'lbl' }, t('Temperature'), temp, h('span', { class: 'hint' }, t('0 = fokus dan konsisten, 1.5 = lebih kreatif.'))),
          h('label', { class: 'lbl' }, t('Riwayat percakapan'), hist, h('span', { class: 'hint' }, t('Jumlah pesan terakhir yang dikirim sebagai konteks (0–40).')))),
        h('label', { class: 'lbl' }, t('Instruksi sistem tambahan'), prompt, h('span', { class: 'hint' }, t('Opsional. Ditambahkan ke prompt bawaan, mis. gaya jawaban atau aturan khusus.')))),
      section(t('Google OAuth (Drive & Calendar)'), t('Buat OAuth 2.0 Client ID tipe Web application di Google Cloud Console, aktifkan Google Drive API dan Google Calendar API, lalu daftarkan Redirect URI di bawah persis sama.'),
        h('div', { class: 'grid g2' },
          h('label', { class: 'lbl' }, t('URL publik dashboard'), publicUrl, h('span', { class: 'hint' }, t('Basis URL yang Anda pakai membuka dashboard, mis. https://host.tailnet.ts.net:8443. Kosongkan untuk mengikuti alamat permintaan.'))),
          h('label', { class: 'lbl' }, t('Redirect URI'), redirectShow, h('span', { class: 'hint' }, t('Salin nilai ini ke Authorized redirect URIs di Google Cloud Console.'))),
          h('label', { class: 'lbl' }, t('Google Client ID'), clientId),
          h('label', { class: 'lbl' }, t('Google Client Secret'), clientSecret)),
        s.hasGoogleClientSecret && h('label', { class: 'row', style: { gap: '8px', alignItems: 'center', fontSize: '13px' } }, clearSecret, t('Hapus Client Secret yang tersimpan'))),
      section(t('Google Maps'), t('Google Maps Platform memakai API key. Aktifkan Geocoding API, Places API, dan Directions API untuk key ini.'),
        h('label', { class: 'lbl' }, t('Maps API key'), mapsKey),
        s.hasMapsApiKey && h('label', { class: 'row', style: { gap: '8px', alignItems: 'center', fontSize: '13px' } }, clearMaps, t('Hapus API key yang tersimpan'))),
      h('div', null, saveBtn));
  };
  load();
  return () => { stopped = true; };
}
