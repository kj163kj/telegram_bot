import { useEffect, useState } from 'react'
import { createPortal } from 'react-dom'
import { Plus, ShieldCheck, Trash2, UserCog, X } from 'lucide-react'
import { adminApi } from '../../api.js'

const blankForm = {
  username: '',
  password: '',
  role: 'group_admin',
  telegram_user_id: '',
  display_name: '',
  active: 1,
  first_login_completed: 1,
  chat_ids: []
}

export default function UserManager({ embedded = false }) {
  const [items, setItems] = useState([])
  const [groups, setGroups] = useState([])
  const [form, setForm] = useState(blankForm)
  const [editing, setEditing] = useState(null)
  const [showEditor, setShowEditor] = useState(false)
  const [error, setError] = useState('')

  async function load() {
    const [usersData, groupsData] = await Promise.all([
      adminApi.adminUsers(),
      adminApi.groups()
    ])
    setItems(usersData.items || [])
    setGroups((groupsData.items || []).filter((group) => Number(group.chat_id) !== 0))
  }

  useEffect(() => {
    load().catch((err) => setError(err.message))
  }, [])

  useEffect(() => {
    if (!showEditor) return
    function handleKeyDown(event) {
      if (event.key === 'Escape') setShowEditor(false)
    }
    window.addEventListener('keydown', handleKeyDown)
    return () => window.removeEventListener('keydown', handleKeyDown)
  }, [showEditor])

  function openEditor(item = null) {
    setError('')
    setEditing(item)
    setForm(item ? {
      username: item.username || '',
      password: '',
      role: item.role || 'group_admin',
      telegram_user_id: item.telegram_user_id || '',
      display_name: item.display_name || '',
      active: Number(item.active ?? 1),
      first_login_completed: Number(item.first_login_completed ?? 1),
      chat_ids: item.chat_ids || []
    } : blankForm)
    setShowEditor(true)
  }

  function update(key, value) {
    setForm((prev) => ({ ...prev, [key]: value }))
  }

  function toggleGroup(chatId) {
    const id = Number(chatId)
    const next = form.chat_ids.includes(id)
      ? form.chat_ids.filter((item) => item !== id)
      : [...form.chat_ids, id]
    update('chat_ids', next)
  }

  async function save(event) {
    event.preventDefault()
    setError('')
    const payload = {
      ...form,
      telegram_user_id: form.telegram_user_id === '' ? null : Number(form.telegram_user_id),
      active: Number(form.active ? 1 : 0),
      first_login_completed: Number(form.role === 'group_admin' && !form.password && !editing ? 0 : form.first_login_completed ? 1 : 0),
      chat_ids: form.role === 'group_admin' ? form.chat_ids.map(Number) : []
    }
    try {
      if (editing) await adminApi.updateAdminUser(editing.id, payload)
      else await adminApi.createAdminUser(payload)
      setShowEditor(false)
      setEditing(null)
      setForm(blankForm)
      await load()
    } catch (err) {
      setError(err.message)
    }
  }

  async function remove(item) {
    if (!window.confirm('确认删除管理员「' + (item.username || item.display_name || item.id) + '」？此操作不可撤销。')) return
    setError('')
    try {
      await adminApi.deleteAdminUser(item.id)
      await load()
    } catch (err) {
      setError(err.message)
    }
  }

  const editor = showEditor ? (
    <div className="sheet-backdrop keyword-backdrop user-backdrop" role="presentation" onMouseDown={() => setShowEditor(false)}>
      <form className="setting-sheet question-sheet keyword-sheet user-sheet" onSubmit={save} onMouseDown={(event) => event.stopPropagation()}>
        <header>
          <div>
            <h2>{editing ? '编辑管理员' : '新增管理员'}</h2>
            <p>普通管理员首次可通过 Telegram ID 登录，完成后再设置账号密码。</p>
          </div>
          <button className="icon-button" type="button" onClick={() => setShowEditor(false)} title="关闭"><X size={18} /></button>
        </header>

        <div className="user-sheet-body">
          <section className="nm-form-list">
            <label className="nm-form-item nm-form-item-input">
              <span><strong>显示名称</strong><small>后台列表中展示</small></span>
              <input value={form.display_name} onChange={(event) => update('display_name', event.target.value)} />
            </label>
            <label className="nm-form-item nm-form-item-input">
              <span><strong>用户名</strong><small>首次 Telegram 登录前可填占位名</small></span>
              <input value={form.username} onChange={(event) => update('username', event.target.value)} required />
            </label>
            <label className="nm-form-item nm-form-item-input">
              <span><strong>密码</strong><small>{editing ? '留空则不修改密码' : '普通管理员也可先留空等待首登设置'}</small></span>
              <input type="password" value={form.password} onChange={(event) => update('password', event.target.value)} />
            </label>
            <label className="nm-form-item nm-form-item-input">
              <span><strong>Telegram 用户 ID</strong><small>用于 Telegram 登录识别</small></span>
              <input value={form.telegram_user_id} onChange={(event) => update('telegram_user_id', event.target.value)} inputMode="numeric" />
            </label>
          </section>

          <section className="nm-form-list keyword-choice-list">
            <strong className="nm-form-list-title">角色</strong>
            <div className="ai-format-list">
              {[
                { value: 'super_admin', label: '超级管理员', description: '可管理全部群组和全局设置' },
                { value: 'group_admin', label: '普通管理员', description: '只能管理授权群组' }
              ].map((role) => (
                <button
                  className={form.role === role.value ? 'sheet-option active' : 'sheet-option'}
                  type="button"
                  key={role.value}
                  onClick={() => update('role', role.value)}
                >
                  <strong>{role.label}</strong>
                  <small>{role.description}</small>
                </button>
              ))}
            </div>
          </section>

          {form.role === 'group_admin' && (
            <section className="nm-form-list user-group-list">
              <strong className="nm-form-list-title">授权群组</strong>
              {groups.map((group) => (
                <button
                  className={form.chat_ids.includes(Number(group.chat_id)) ? 'nm-toggle-row active' : 'nm-toggle-row'}
                  type="button"
                  key={group.chat_id}
                  onClick={() => toggleGroup(group.chat_id)}
                >
                  <span className="nm-toggle-copy">
                    <strong>{group.title || group.chat_id}</strong>
                    <small>{group.chat_id}</small>
                  </span>
                  <span className="nm-switch" aria-hidden="true"><i /></span>
                </button>
              ))}
            </section>
          )}

          <button className={form.active ? 'nm-toggle-row active' : 'nm-toggle-row'} type="button" onClick={() => update('active', form.active ? 0 : 1)}>
            <span className="nm-toggle-copy">
              <strong>启用账号</strong>
              <small>{form.active ? '允许登录后台' : '禁止继续登录'}</small>
            </span>
            <span className="nm-switch" aria-hidden="true"><i /></span>
          </button>
        </div>

        <div className="keyword-sheet-actions">
          <button className="primary-button" type="submit"><Plus size={18} />保存用户</button>
        </div>
      </form>
    </div>
  ) : null

  return (
    <div className={embedded ? 'admin-page user-manager-page embedded' : 'admin-page user-manager-page'}>
      <header className="nm-manager-toolbar">
        <div className="nm-manager-title">
          <span className="nm-manager-mini-icon"><UserCog size={16} /></span>
          <span>
            <h1>{embedded ? '管理员' : '用户管理'}</h1>
            <small>{items.length} 个管理员</small>
          </span>
        </div>
        <button className="primary-button compact nm-manager-add" type="button" onClick={() => openEditor()}>
          <Plus size={16} />新增用户
        </button>
      </header>

      {error && <p className="error-text">{error}</p>}

      <section className="settings-list user-manager-list">
        {items.map((item) => (
          <article className="question-card nm-question-item user-card" key={item.id}>
            <header>
              <span className="question-index-icon"><ShieldCheck size={15} /></span>
              <strong>{item.display_name || item.username}</strong>
              <span className={item.active ? 'badge pass' : 'badge fail'}>{item.active ? '启用' : '停用'}</span>
            </header>
            <div className="question-options-preview">
              <span className="answer-chip active">{roleLabel(item.role)}</span>
              <span className="answer-chip">@{item.username}</span>
              {item.telegram_user_id && <span className="answer-chip">TG {item.telegram_user_id}</span>}
              {item.role === 'group_admin' && <span className="answer-chip">{item.chat_ids?.length || 0} 个群</span>}
              {item.role === 'group_admin' && !item.first_login_completed && <span className="answer-chip">待首登设置</span>}
            </div>
            <footer>
              <button className="secondary-button compact" type="button" onClick={() => openEditor(item)}>编辑</button>
              <button className="icon-button danger" type="button" onClick={() => remove(item)} title="删除"><Trash2 size={18} /></button>
            </footer>
          </article>
        ))}
      </section>

      {/* Render inside the admin shell so the dialog inherits admin form and switch styles. */}
      {typeof document === 'undefined' ? editor : createPortal(editor, document.getElementById('admin-feature-modal-root') || document.body)}
    </div>
  )
}

function roleLabel(role) {
  return role === 'super_admin' ? '超级管理员' : '普通管理员'
}
