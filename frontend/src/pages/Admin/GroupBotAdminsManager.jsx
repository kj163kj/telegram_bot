import { useEffect, useState } from 'react'
import { Bot, Plus, Trash2, UserCog, X } from 'lucide-react'
import { adminApi } from '../../api.js'
import { DialogBackdrop, DialogPresence } from './DialogPresence.jsx'
import { SettingSection } from './SettingsLayout.jsx'

export default function GroupBotAdminsManager({ chatId = 0, group }) {
  const [admins, setAdmins] = useState([])
  const [editor, setEditor] = useState(null)
  const [error, setError] = useState('')
  const [saving, setSaving] = useState(false)

  async function load() {
    const data = await adminApi.groupBotAdmins(chatId)
    setAdmins(data.items || [])
    setError(data.sync_error || '')
  }

  useEffect(() => {
    setError('')
    load().catch((err) => setError(err.message))
  }, [chatId])

  useEffect(() => {
    if (!editor) return
    function handleKeyDown(event) {
      if (event.key === 'Escape') setEditor(null)
    }
    window.addEventListener('keydown', handleKeyDown)
    return () => window.removeEventListener('keydown', handleKeyDown)
  }, [editor])

  async function saveAdmin(event) {
    event.preventDefault()
    const payload = {
      user_id: Number(editor.user_id || 0),
      label: editor.label || '',
      active: Number(editor.active ?? 1),
      notify_enabled: Number(editor.notify_enabled ?? 1),
      management_authorized: Number(editor.management_authorized ?? 0),
      backend_authorized: Number(editor.backend_authorized ?? 0)
    }
    if (saving) return
    setSaving(true)
    setError('')
    try {
      if (editor.id) await adminApi.updateGroupBotAdmin(editor.id, { ...payload, expected_version: editor.version })
      else await adminApi.createGroupBotAdmin(chatId, payload)
      setEditor(null)
      await load()
    } catch (err) { setError(err.message) } finally { setSaving(false) }
  }

  async function deleteAdmin(id) {
    if (saving || !window.confirm('删除该群的授权记录？')) return
    setSaving(true)
    try { await adminApi.deleteGroupBotAdmin(id); await load() } catch (err) { setError(err.message) } finally { setSaving(false) }
  }

  return (
    <div className="admin-page group-admins-page">
      <header className="nm-manager-toolbar">
        <div className="nm-manager-title">
          <span className="nm-manager-mini-icon"><UserCog size={16} /></span>
          <span>
            <h1>群组管理员</h1>
            <small>{group?.title || '当前群'} · {admins.length} 个管理员</small>
          </span>
        </div>
        <button className="primary-button compact nm-manager-add" type="button" onClick={() => setEditor({ user_id: '', label: '', active: 1 })}>
          <Plus size={16} />新增管理员
        </button>
      </header>
      {error && <p className="error-text">{error}</p>}
      {admins.length === 0 ? (
        <section className="nm-empty-state">
          <span className="nm-empty-icon"><UserCog size={22} /></span>
          <h2>还没有群组管理员</h2>
          <p>请确认 Bot 已加入当前群并拥有管理员权限，或者手动添加 Telegram User ID。</p>
          <button className="primary-button compact nm-manager-add" type="button" onClick={() => setEditor({ user_id: '', label: '', active: 1 })}>
            <Plus size={16} />添加管理员
          </button>
        </section>
      ) : (
        [
          { key: 'telegram', title: '群内管理员', description: 'Telegram 群内的群主和管理员，自动加入并定期同步', items: admins.filter((admin) => admin.source === 'telegram') },
          { key: 'manual', title: '手动添加', description: '额外的通知接收人', items: admins.filter((admin) => admin.source !== 'telegram') }
        ].filter((section) => section.items.length).map((section) => (
          <SettingSection key={section.key} title={section.title} description={section.description}>
            {section.items.map((admin) => (
              <article className="question-card nm-question-item" key={admin.id}>
                <header>
                  <span className="question-index-icon"><Bot size={15} /></span>
                  <strong>{admin.label || admin.user_id}</strong>
                  <span className={admin.active ? 'badge pass' : 'badge fail'}>{admin.active ? '启用' : '停用'}</span>
                </header>
                <div className="question-options-preview">
                  <span className="answer-chip">{admin.user_id}</span>
                  <span className={admin.source === 'telegram' ? 'answer-chip active' : 'answer-chip'}>
                    {admin.source === 'telegram' ? 'TG 群内管理员' : '手动添加'}
                  </span>
                </div>
                <footer>
                  <button className="secondary-button compact" type="button" onClick={() => setEditor(admin)}>编辑</button>
                  {admin.source !== 'telegram' && <button className="icon-button danger" type="button" onClick={() => deleteAdmin(admin.id)} title="删除"><Trash2 size={18} /></button>}
                </footer>
              </article>
            ))}
          </SettingSection>
        ))
      )}
      <DialogPresence open={!!editor}>{editor && <AdminEditor admin={editor} saving={saving} error={error} onChange={setEditor} onClose={() => { if (!saving) setEditor(null) }} onSave={saveAdmin} />}</DialogPresence>
    </div>
  )
}

function AdminEditor({ admin, saving, error, onChange, onClose, onSave }) {
  return (
    <DialogBackdrop className="sheet-backdrop keyword-backdrop" onMouseDown={onClose}>
      <form className="setting-sheet question-sheet keyword-sheet" role="dialog" aria-modal="true" aria-label={admin.id ? '编辑群组管理员' : '新增群组管理员'} onSubmit={onSave} onMouseDown={(event) => event.stopPropagation()}>
        <header>
          <div>
            <h2>{admin.id ? '编辑群组管理员' : '新增群组管理员'}</h2>
            <p>该用户需要先私聊过 Bot，Bot 才能私发通知。</p>
          </div>
          <button className="icon-button" type="button" onClick={onClose} title="关闭"><X size={18} /></button>
        </header>
        <section className="nm-form-list">
          <label className="nm-form-item nm-form-item-input">
            <span><strong>Telegram User ID</strong><small>只作用于当前群</small></span>
            <input type="number" disabled={admin.source === 'telegram'} value={admin.user_id} onChange={(event) => onChange({ ...admin, user_id: event.target.value })} autoFocus />
          </label>
          <label className="nm-form-item nm-form-item-input">
            <span><strong>备注</strong><small>方便后台识别</small></span>
            <input value={admin.label || ''} onChange={(event) => onChange({ ...admin, label: event.target.value })} />
          </label>
        </section>
        <button className={admin.active ? 'nm-toggle-row active' : 'nm-toggle-row'} type="button" onClick={() => onChange({ ...admin, active: admin.active ? 0 : 1 })}>
          <span className="nm-toggle-copy"><strong>启用记录</strong></span>
          <span className="nm-switch" aria-hidden="true"><i /></span>
        </button>
        {[
          ['notify_enabled', '接收通知', 1],
          ['management_authorized', '群管理指令授权', 0],
          ['backend_authorized', '后台访问授权', 0]
        ].map(([key, label, fallback]) => {
          const active = Number(admin[key] ?? fallback) === 1
          return <button key={key} className={active ? 'nm-toggle-row active' : 'nm-toggle-row'} type="button" disabled={saving} onClick={() => onChange({ ...admin, [key]: active ? 0 : 1 })}>
            <span className="nm-toggle-copy"><strong>{label}</strong></span>
            <span className="nm-switch" aria-hidden="true"><i /></span>
          </button>
        })}
        {error && <p className="error-text">{error}</p>}
        <div className="keyword-sheet-actions">
          <button className="primary-button" type="submit" disabled={saving}>{saving ? '保存中…' : '保存管理员'}</button>
        </div>
      </form>
    </DialogBackdrop>
  )
}
