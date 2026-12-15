import { Plus, Trash2 } from 'lucide-react'

export default function LinkButtonFields({ buttons, onChange, columns = 2 }) {
  function updateButton(index, key, value) {
    onChange(buttons.map((button, buttonIndex) => (
      buttonIndex === index ? { ...button, [key]: value } : button
    )))
  }

  function addButton() {
    if (buttons.length >= 8) return
    onChange([...buttons, { text: '', url: '' }])
  }

  function removeButton(index) {
    onChange(buttons.filter((_, buttonIndex) => buttonIndex !== index))
  }

  return (
    <>
      <section className="nm-form-list verification-success-buttons">
        <div className="nm-form-list-title keyword-button-title">
          <strong>跳转按钮</strong>
          <button className="secondary-button compact keyword-add-button" type="button" disabled={buttons.length >= 8} onClick={addButton}>
            <Plus size={14} />添加按钮
          </button>
        </div>
        {buttons.map((button, index) => (
          <div className="keyword-button-row" key={index}>
            <input aria-label={`按钮 ${index + 1} 文字`} maxLength="64" value={button.text} placeholder={`按钮 ${index + 1}`} onChange={(event) => updateButton(index, 'text', event.target.value)} />
            <input aria-label={`按钮 ${index + 1} 链接`} value={button.url} placeholder="https:// 或 tg://" onChange={(event) => updateButton(index, 'url', event.target.value)} />
            <button className="icon-button danger" type="button" onClick={() => removeButton(index)} title="删除按钮"><Trash2 size={18} /></button>
          </div>
        ))}
        {!buttons.length && <p className="verification-success-empty">未添加按钮</p>}
      </section>
      {!!buttons.length && (
        <section className="verification-success-preview">
          <strong className="nm-form-list-title">按钮预览</strong>
          <div style={{ gridTemplateColumns: `repeat(${columns}, minmax(0, 1fr))` }}>
            {buttons.map((button, index) => (
              <span key={index}>{button.text || `按钮 ${index + 1}`}</span>
            ))}
          </div>
        </section>
      )}
    </>
  )
}

export function validButtonUrl(value) {
  try {
    const url = new URL(value)
    return ['http:', 'https:', 'tg:'].includes(url.protocol)
  } catch {
    return false
  }
}
