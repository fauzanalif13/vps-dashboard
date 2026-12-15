import { h, clear, btn, iconBtn, act, loading, toast, fail, confirmDialog } from '../ui.js';
import { t } from '../i18n.js';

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
    if (id === 'router') return t('Router bawaan');
    const p = (d.providers || []).find((x) => x.id === id);
    return p ? t(p.label) : id;
  };

  const load = async () => {
    clear(grid, loading());
    let d;
    try { d = await act('ai.provider.list'); } catch (e) { clear(grid, h('p', { class: 'bad' }, e.message)); return; }
    const active = d.active || 'router';
    const eff = d.effective || {};
    status.textContent = t('Dipakai Claude Code sekarang: {name}', { name: labelOf(d, active) }) +
      (eff.baseURL ? ' · ' + eff.baseURL : '') + (eff.model ? ' · ' + t('model {model}', { model: eff.model }) : '');
    clear(grid, [routerTile(d.router || {}, active)].concat((d.providers || []).map((p) => providerTile(p, active))));
    onChange && onChange(active);
  };

  const routerTile = (r, active) => {
    const on = active === 'router';
    return h('div', { class: 'ar-tile' + (on ? ' on' : '') },
      h('div', { class: 'top' }, h('b', null, t('Router bawaan')), on && h('span', { class: 'badge accent' }, t('aktif'))),
      h('span', { class: 'ar-note' }, t('OmniRoute di VPS ini. Claude Code memakainya secara bawaan.')),
      r.baseURL && h('span', { class: 'mono muted', style: { fontSize: '12px', overflowWrap: 'anywhere' } }, r.baseURL + (r.model ? ' · ' + r.model : '')),
      h('div', { class: 'ar-actions' }, btn(on ? t('Aktif') : t('Kembali ke router'), { kind: 'primary', icon: 'play', sm: true, disabled: on, onclick: async () => {
        if (!(await confirmDialog({ title: t('Kembali ke router bawaan?'), text: t('Claude Code di VPS ini kembali memakai OmniRoute. Sesi yang sedang berjalan tidak berubah.'), ok: t('Kembali') }))) return;
        try { await act('ai.provider.use', { id: 'router' }); toast(t('Router bawaan aktif.')); load(); } catch (e) { fail(e); }
      } })));
  };

  const providerTile = (p, active) => {
    const on = active === p.id;
    const base = h('input', { class: 'field mono', value: p.baseURL || p.defaultBaseURL || '', placeholder: 'https://…', autocomplete: 'off', spellcheck: 'false' });
    const model = h('input', { class: 'field mono', value: p.model || p.defaultModel || '', placeholder: t('nama model'), autocomplete: 'off', spellcheck: 'false' });
    const key = h('input', { class: 'field mono', type: 'password', autocomplete: 'off', spellcheck: 'false', placeholder: p.hasKey ? t('tersimpan ({tail})', { tail: p.keyTail }) : 'sk-…' });

    const save = async (use) => {
      const body = { id: p.id, baseURL: base.value.trim(), model: model.value.trim(), apiKey: key.value.trim() };
      if (use && !(await confirmDialog({ title: t('Gunakan {name}?', { name: t(p.label) }), text: t('Claude Code di VPS ini akan memakai {name} untuk sesi baru. Sesi yang sedang berjalan tidak berubah.', { name: t(p.label) }), ok: t('Gunakan') }))) return;
      try {
        await act('ai.provider.save', body);
        if (use) await act('ai.provider.use', { id: p.id });
        toast(use ? t('{name} aktif. Berlaku untuk sesi Claude Code baru.', { name: t(p.label) }) : (body.apiKey ? t('{name} disimpan.', { name: t(p.label) }) : t('{name} disimpan. Key lama dipertahankan.', { name: t(p.label) })));
        load();
      } catch (e) { fail(e); }
    };

    return h('div', { class: 'ar-tile' + (on ? ' on' : '') },
      h('div', { class: 'top' }, h('b', null, t(p.label)),
        on && h('span', { class: 'badge accent' }, t('aktif')),
        h('span', { class: 'badge ' + (p.hasKey ? 'ok' : 'warn') }, p.hasKey ? t('key tersimpan') : t('belum ada key'))),
      p.hint && h('span', { class: 'ar-note' }, t(p.hint)),
      h('div', { class: 'form' },
        h('label', { class: 'lbl' }, 'Base URL', base),
        h('label', { class: 'lbl' }, 'Model', model),
        h('label', { class: 'lbl' }, 'API Key', key)),
      h('div', { class: 'ar-actions' },
        btn(t('Simpan'), { sm: true, icon: 'check', onclick: () => save(false) }),
        btn(on ? t('Aktif') : t('Simpan & gunakan'), { kind: 'primary', icon: 'play', sm: true, disabled: on, onclick: () => save(true) }),
        p.hasKey && iconBtn('trash', t('Hapus key {name}', { name: t(p.label) }), async () => {
          if (!(await confirmDialog({ title: t('Hapus key {name}?', { name: t(p.label) }), text: t('Key yang tersimpan dihapus. Provider ini tidak bisa dipakai sampai key baru diisi.'), ok: t('Hapus'), danger: true }))) return;
          try { await act('ai.provider.clear', { id: p.id }); toast(t('Key dihapus.')); load(); } catch (e) { fail(e); }
        }, { sm: true })));
  };

  load();
  return root;
}
