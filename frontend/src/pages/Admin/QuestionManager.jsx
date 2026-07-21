import { useEffect, useState } from 'react'
import { Check, CheckCircle2, Circle, FileQuestion, ListChecks, Pencil, Plus, Power, Trash2, X } from 'lucide-react'
import { adminApi } from '../../api.js'

const blank = {
  content: '',
  options: ['', ''],
  answer_index: 0,
  active: 1
}

export default function QuestionManager({ chatId = 0, group }) {
  const [items, setItems] = useState([])
  const [form, setForm] = useState(blank)
  const [editing, setEditing] = useState(null)
  const [showEditor, setShowEditor] = useState(false)
  const [error, setError] = useState('')

  async function load() {
    const data = await adminApi.questions(chatId)
    setItems(data.items || [])
  }

  useEffect(() => {
    load().catch((err) => setError(err.message))
  }, [chatId])

  function update(key, value) {
    setForm((prev) => ({ ...prev, [key]: value }))
  }

  function updateOption(index, value) {
    setForm((prev) => ({
      ...prev,
      options: prev.options.map((option, optionIndex) => optionIndex === index ? value : option)
    }))
  }

  function addOption() {
    setForm((prev) => ({ ...prev, options: [...prev.options, ''] }))
  }

  function removeOption(index) {
    setForm((prev) => {
      const options = prev.options.filter((_, optionIndex) => optionIndex !== index)
      return { ...prev, options, answer_index: Math.min(prev.answer_index, options.length - 1) }
    })
  }

  function openEditor(item = null) {
    setError('')
    setEditing(item)
    setForm(item ? {
      content: item.content || '',
      options: Array.isArray(item.options) && item.options.length >= 2 ? item.options : ['', ''],
      answer_index: Number(item.answer_index || 0),
      active: Number(item.active ?? 1)
    } : blank)
    setShowEditor(true)
  }

  function closeEditor() {
    setShowEditor(false)
    setEditing(null)
    setForm(blank)
  }

  async function save(event) {
    event.preventDefault()
    const options = form.options.map((option) => option.trim())
    if (!form.content.trim() || options.length < 2 || options.some((option) => !option)) {
      setError('请填写题目和至少两个选项')
      return
    }
    const payload = { ...form, content: form.content.trim(), options, chat_id: chatId, active: Number(form.active ?? 1) }
    if (editing) await adminApi.updateQuestion(editing.id, payload)
    else await adminApi.createQuestion(payload)
    closeEditor()
    await load()
  }

  async function remove(id) {
    await adminApi.deleteQuestion(id)
    await load()
  }

  async function toggle(id) {
    await adminApi.toggleQuestion(id)
    await load()
  }

  return (
    <div className="admin-page">
      <header className="page-header nm-manager-toolbar">
        <div className="nm-manager-title">
          <span className="nm-manager-mini-icon"><ListChecks size={16} /></span>
          <span>
            <h1>题库管理</h1>
            <small>{items.length} 道题目</small>
          </span>
        </div>
        <button className="primary-button compact nm-manager-add" onClick={() => openEditor()}><Plus size={16} />新增题目</button>
      </header>
      {error && <p className="error-text">{error}</p>}
      <div className="manager-layout single-column">
        <section className="settings-list">
          <div className="feature-intro compact-intro">
            <div className="feature-icon"><ListChecks size={30} /></div>
            <h1>{group?.title || '默认题库'}</h1>
            <p>{items.length} 道题目</p>
          </div>
          {items.map((item) => (
            <article className="question-card nm-question-item" key={item.id} onDoubleClick={() => openEditor(item)}>
              <header>
                <span className="question-index-icon"><FileQuestion size={15} /></span>
                <strong>{item.content}</strong>
                <span className={item.active ? 'badge pass' : 'badge fail'}>{item.active ? '启用' : '停用'}</span>
              </header>
              <div className="question-options-preview">
                {(item.options || []).map((option, index) => (
                  <span className={item.answer_index === index ? 'answer-chip active' : 'answer-chip'} key={`${item.id}-${index}`}>
                    {item.answer_index === index && <CheckCircle2 size={13} />}
                    {optionLabel(index)}. {option}
                  </span>
                ))}
              </div>
              <footer>
                <button className="secondary-button compact" onClick={() => openEditor(item)}><Pencil size={15} />编辑</button>
                <button className="secondary-button compact" onClick={() => toggle(item.id)}><Power size={15} />{item.active ? '停用' : '启用'}</button>
                <button className="icon-button danger" onClick={() => remove(item.id)} title="删除"><Trash2 size={18} /></button>
              </footer>
            </article>
          ))}
          {!items.length && (
            <section className="nm-empty-state">
              <div className="nm-empty-icon"><ListChecks size={34} /></div>
              <h2>暂无题目</h2>
              <p>{group?.title || '当前群'} 还没有验证题目。</p>
              <button className="primary-button compact" onClick={() => openEditor()}><Plus size={16} />新增题目</button>
            </section>
          )}
        </section>
      </div>
      {showEditor && (
        <div className="sheet-backdrop" role="presentation" onMouseDown={closeEditor}>
          <form className="setting-sheet question-sheet" onSubmit={save} onMouseDown={(event) => event.stopPropagation()}>
            <header>
              <div>
                <h2>{editing ? '编辑题目' : '新增题目'}</h2>
                <p>最少两个选项，勾选一个正确答案。</p>
              </div>
              <button className="icon-button" type="button" onClick={closeEditor} title="关闭"><X size={18} /></button>
            </header>
            <section className="nm-form-list">
              <label className="nm-form-item nm-form-item-input">
                <span>
                  <strong>题目</strong>
                  <small>用户在 Mini App 中看到的题干</small>
                </span>
                <input value={form.content} onChange={(e) => update('content', e.target.value)} autoFocus />
              </label>
            </section>
            <section className="nm-form-list option-editor">
              <strong className="nm-form-list-title">选项</strong>
              {form.options.map((option, index) => (
                <div className={form.answer_index === index ? 'option-edit-row nm-option-row active' : 'option-edit-row nm-option-row'} key={index}>
                  <label className="nm-option-input">
                    <span className="option-letter">{optionLabel(index)}</span>
                    <input value={option} placeholder={`选项 ${optionLabel(index)}`} onChange={(e) => updateOption(index, e.target.value)} />
                  </label>
                  <button
                    className={form.answer_index === index ? 'answer-select-button active' : 'answer-select-button'}
                    type="button"
                    onClick={() => update('answer_index', index)}
                    title="设为正确答案"
                  >
                    {form.answer_index === index ? <Check size={14} /> : <Circle size={14} />}
                    <span>正确</span>
                  </button>
                  <button className="icon-button danger" type="button" disabled={form.options.length <= 2} onClick={() => removeOption(index)} title="删除选项">
                    <Trash2 size={18} />
                  </button>
                </div>
              ))}
            </section>
            <button className={form.active ? 'nm-toggle-row active' : 'nm-toggle-row'} type="button" onClick={() => update('active', form.active ? 0 : 1)}>
              <span className="nm-toggle-copy">
                <strong>启用题目</strong>
                <small>{form.active ? '保存后会参与抽题' : '保存后先停用，不参与抽题'}</small>
              </span>
              <span className="nm-switch" aria-hidden="true"><i /></span>
            </button>
            <button className="secondary-button nm-sheet-wide-button" type="button" onClick={addOption}><Plus size={18} />添加选项</button>
            <button className="primary-button" type="submit">{editing ? <Check size={18} /> : <Plus size={18} />}{editing ? '保存题目' : '创建题目'}</button>
          </form>
        </div>
      )}
    </div>
  )
}

function optionLabel(index) {
  const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ'
  return alphabet[index] || String(index + 1)
}
