import { useEffect } from 'react'
import { hasPendingMutation } from '../../api.js'

export default function useDraftProtection() {
  useEffect(() => {
    const dirty = new Set()
    function prune() { for (const form of dirty) if (!form.isConnected) dirty.delete(form); return dirty.size > 0 }
    function edit(event) { const form = event.target.closest?.('.admin-shell form'); if (form) dirty.add(form) }
    function saved(event) { if (event.detail?.form) dirty.delete(event.detail.form) }
    function leave(event) { if (prune()) { event.preventDefault(); event.returnValue = '' } }
    function navigate(event) {
      const button = event.type === 'click' ? event.target.closest?.('button') : null
      const backdrop = event.type === 'mousedown' && event.target.matches?.('.sheet-backdrop, .keyword-backdrop, .spam-rule-backdrop')
      const close = button && (button.getAttribute('title') === '关闭' || button.textContent.trim() === '取消')
      const navigation = button?.matches('.nav-button, .group-main-button, .object-feature-button, .pane-back-button, .mobile-feature-back, .admin-mobile-top-user')
      if (button?.matches('.sheet-option, .nm-choice-pill, .choice-button, .nm-choice-button, .permission-toggle')) edit(event)
      if ((navigation || close || backdrop) && hasPendingMutation()) { event.preventDefault(); event.stopImmediatePropagation(); return }
      if ((!close && !navigation && !backdrop) || !prune()) return
      if (!window.confirm('存在未保存的修改，确认放弃？')) { event.preventDefault(); event.stopImmediatePropagation() }
      else dirty.clear()
    }
    document.addEventListener('input', edit, true)
    document.addEventListener('change', edit, true)
    document.addEventListener('click', navigate, true)
    document.addEventListener('mousedown', navigate, true)
    window.addEventListener('beforeunload', leave)
    window.addEventListener('admin-draft-saved', saved)
    return () => {
      document.removeEventListener('input', edit, true); document.removeEventListener('change', edit, true); document.removeEventListener('click', navigate, true)
      document.removeEventListener('mousedown', navigate, true)
      window.removeEventListener('beforeunload', leave); window.removeEventListener('admin-draft-saved', saved)
    }
  }, [])
}
