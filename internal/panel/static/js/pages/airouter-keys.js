import { h, clear, btn, iconBtn, act, loading, toast, fail, confirmDialog } from '../ui.js';

// External AI providers (OpenAI, Anthropic, Kimi, DeepSeek, Custom) and the
// switch back to the built-in router. Values live in ~/.claude/providers.json
// on the VPS; keys never come back to the browser in full. "Gunakan" writes
// endpoint + key + model into ~/.claude/settings.json for new Claude Code
// sessions. Rendered inside the AI Router page.
export default function aiKeys(onChange) {
  const grid = h('div', { class: 'ar-grid' });
  const status = h('p', { class: 'ar-note' });
  const root = h('div', { class: 'ar-body' }, status, grid);

  const labelOf = (d, id) => {
    if (id === 'router') return 'Router bawaan';
    const p = (d.providers || []).find((x) => x.id === id);
    return p ? p.label : id;
  };

  const load = async () => {
    clear(grid, loading());
    let d;
    try { d = await act('ai.provider.list'); } catch (e) { clear(grid, h('p', { class: 'bad' }, e.message)); return; }
    const active = d.active || 'router';
    const eff = d.effective || {};
    status.textContent = 'Dipakai Claude Code sekarang: ' + labelOf(d, active) +
      (eff.baseURL ? ' · ' + eff.baseURL : '') + (eff.model ? ' · model ' + eff.model : '');
    clear(grid, [routerTile(d.router || {}, active)].concat((d.providers || []).map((p) => providerTile(p, active))));
    onChange && onChange(active);
  };

  const routerTile = (r, active) => {
    const on = active === 'router';
    return h('div', { class: 'ar-tile' + (on ? ' on' : '') },
      h('div', { class: 'top' }, h('b', null, 'Router bawaan'), on && h('span', { class: 'badge accent' }, 'aktif')),
      h('span', { class: 'ar-note' }, 'OmniRoute di VPS ini. Claude Code memakainya secara bawaan.'),
      r.baseURL && h('span', { class: 'mono muted', style: { fontSize: '12px', overflowWrap: 'anywhere' } }, r.baseURL + (r.model ? ' · ' + r.model : '')),
      h('div', { class: 'ar-actions' }, btn(on ? 'Aktif' : 'Kembali ke router', { kind: 'primary', icon: 'play', sm: true, disabled: on, onclick: async () => {
        if (!(await confirmDialog({ title: 'Kembali ke router bawaan?', text: 'Claude Code di VPS ini kembali memakai OmniRoute. Sesi yang sedang berjalan tidak berubah.', ok: 'Kembali' }))) return;
        try { await act('ai.provider.use', { id: 'router' }); toast('Router bawaan aktif.'); load(); } catch (e) { fail(e); }
      } })));
  };

  const providerTile = (p, active) => {
    const on = active === p.id;
    const base = h('input', { class: 'field mono', value: p.baseURL || p.defaultBaseURL || '', placeholder: 'https://…', autocomplete: 'off', spellcheck: 'false' });
    const model = h('input', { class: 'field mono', value: p.model || p.defaultModel || '', placeholder: 'nama model', autocomplete: 'off', spellcheck: 'false' });
    const key = h('input', { class: 'field mono', type: 'password', autocomplete: 'off', spellcheck: 'false', placeholder: p.hasKey ? 'tersimpan (' + p.keyTail + ')' : 'sk-…' });

    const save = async (use) => {
      const body = { id: p.id, baseURL: base.value.trim(), model: model.value.trim(), apiKey: key.value.trim() };
      if (use && !(await confirmDialog({ title: 'Gunakan ' + p.label + '?', text: 'Claude Code di VPS ini akan memakai ' + p.label + ' untuk sesi baru. Sesi yang sedang berjalan tidak berubah.', ok: 'Gunakan' }))) return;
      try {
        await act('ai.provider.save', body);
        if (use) await act('ai.provider.use', { id: p.id });
        toast(use ? p.label + ' aktif. Berlaku untuk sesi Claude Code baru.' : p.label + ' disimpan.' + (body.apiKey ? '' : ' Key lama dipertahankan.'));
        load();
      } catch (e) { fail(e); }
    };

    return h('div', { class: 'ar-tile' + (on ? ' on' : '') },
      h('div', { class: 'top' }, h('b', null, p.label),
        on && h('span', { class: 'badge accent' }, 'aktif'),
        h('span', { class: 'badge ' + (p.hasKey ? 'ok' : 'warn') }, p.hasKey ? 'key tersimpan' : 'belum ada key')),
      p.hint && h('span', { class: 'ar-note' }, p.hint),
      h('div', { class: 'form' },
        h('label', { class: 'lbl' }, 'Base URL', base),
        h('label', { class: 'lbl' }, 'Model', model),
        h('label', { class: 'lbl' }, 'API Key', key)),
      h('div', { class: 'ar-actions' },
        btn('Simpan', { sm: true, icon: 'check', onclick: () => save(false) }),
        btn(on ? 'Aktif' : 'Simpan & gunakan', { kind: 'primary', icon: 'play', sm: true, disabled: on, onclick: () => save(true) }),
        p.hasKey && iconBtn('trash', 'Hapus key ' + p.label, async () => {
          if (!(await confirmDialog({ title: 'Hapus key ' + p.label + '?', text: 'Key yang tersimpan dihapus. Provider ini tidak bisa dipakai sampai key baru diisi.', ok: 'Hapus', danger: true }))) return;
          try { await act('ai.provider.clear', { id: p.id }); toast('Key dihapus.'); load(); } catch (e) { fail(e); }
        }, { sm: true })));
  };

  load();
  return root;
}
