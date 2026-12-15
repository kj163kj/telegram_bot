import { useEffect, useState } from 'react'
import { Link2, RadioTower, RefreshCw, ShieldCheck, Unlink } from 'lucide-react'
import { adminApi } from '../../api.js'
import { SettingRow, SettingSheet } from './SettingSheet.jsx'
import { SettingSection } from './SettingsLayout.jsx'

export default function DiscussionManager({ chatId, group, canManage, onVerification }) {
  const [state, setState] = useState(null)
  const [error, setError] = useState('')
  const [editing, setEditing] = useState(false)
  const [revision, setRevision] = useState(0)

  useEffect(() => {
    const controller = new AbortController()
    setError('')
    setState(null)
    Promise.all([adminApi.discussion(chatId, controller.signal), adminApi.groupSettings(chatId, controller.signal)])
      .then(([discussion, settings]) => {
        if (!controller.signal.aborted) setState({ discussion, settings })
      })
      .catch((err) => { if (!controller.signal.aborted) setError(err.message) })
    return () => controller.abort()
  }, [chatId, revision])

  const { discussion, settings } = state || {}
  const linked = Boolean(discussion?.channel_id)
  const verification = ['1', 'true', 'yes', 'on'].includes(String(settings?.require_channel_join).toLowerCase())
  const required = verification ? settings.required_channel_chat_id : ''
  const channel = linked ? String(discussion.channel_id) : required
  const name = discussion?.username ? `@${discussion.username}` : discussion?.title
  const refresh = () => setRevision((value) => value + 1)

  async function submit(value) {
    const target = value.trim()
    if (!target) throw new Error('请填写频道 ID 或 @用户名')
    await adminApi.setDiscussion(chatId, target, linked, settings._version)
    setEditing(false)
    refresh()
  }

  return (
    <div className="admin-page">
      <header className="nm-manager-toolbar">
        <div className="nm-manager-title">
          <span className="nm-manager-mini-icon"><RadioTower size={16} /></span>
          <span><h1>频道联动</h1><small>{group.title} · {chatId}</small></span>
        </div>
        <span role="status" className={linked ? 'badge pass' : 'badge'}>{error ? '读取失败' : !state ? '读取中…' : linked ? '已联动' : '未联动'}</span>
      </header>
      {error && <p className="error-text" role="alert">{error}</p>}
      <SettingSection title="频道评论区" description="绑定后，Telegram 会把频道新帖自动转发并置顶到本群。群内对该帖的回复会显示在频道评论区。">
        {state && (
          <SettingRow
            icon={linked ? Unlink : Link2}
            title={linked ? name || '已绑定频道' : '绑定频道'}
            description={linked ? `频道 ID · ${channel}` : verification ? `须绑定当前验证频道 ${required}` : '可独立绑定，无需开启加入频道验证'}
            value={canManage ? (linked ? '解除联动' : '设置') : '仅超级管理员可操作'}
            danger={linked && canManage}
            disabled={!canManage}
            onClick={() => setEditing(true)}
          />
        )}
        <SettingRow icon={RefreshCw} title="刷新联动状态" description="从 Telegram 重新读取当前绑定" value="刷新" onClick={refresh} />
      </SettingSection>
      {state && (
        <SettingSection title="入群验证">
          <SettingRow icon={ShieldCheck} title="入群相关设置" description={verification ? `加入频道验证 · ${required}，必须与联动频道一致` : '开启「加入频道」时，须选择本群的联动频道'} value={verification ? '已开启' : '已关闭'} onClick={onVerification} />
        </SettingSection>
      )}
      <p className="muted">请在「总设置 → 系统配置 → 清理账号」登录同时管理频道和超级群的 Telegram 用户账号。Bot 需要能读取两边的信息，群聊历史须对新成员可见。</p>
      <SettingSheet
        open={editing}
        title={linked ? '解除频道联动' : '绑定频道'}
        description={linked ? '解除后，频道新帖将停止转发和置顶，也不再使用本群作为评论区。入群验证设置保持不变。' : '确认后将直接修改 Telegram 讨论组设置。频道读者可以通过评论区查看本群的讨论。'}
        value={channel}
        renderFields={linked || verification ? () => <p>{linked ? name : '当前验证频道'} {channel} · {group.title}</p> : (draft, setDraft) => (
          <label className="nm-form-list nm-sheet-field-list">
            <span className="nm-form-list-title">频道 ID 或 @用户名</span>
            <input value={draft} onChange={(event) => setDraft(event.target.value)} placeholder="@example 或 -100…" required maxLength={64} />
          </label>
        )}
        confirmText={linked ? '确认解除' : '确认绑定'}
        onConfirm={submit}
        onClose={() => setEditing(false)}
      />
    </div>
  )
}
