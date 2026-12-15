import { useEffect, useState } from 'react'
import { RadioTower, RefreshCw, ShieldCheck } from 'lucide-react'
import { adminApi } from '../../api.js'
import { SettingRow } from './SettingSheet.jsx'
import { SettingSection } from './SettingsLayout.jsx'

export default function DiscussionManager({ chatId, group, onVerification }) {
  const [discussion, setDiscussion] = useState(null)
  const [error, setError] = useState('')
  const [revision, setRevision] = useState(0)

  useEffect(() => {
    const controller = new AbortController()
    setError('')
    setDiscussion(null)
    adminApi.discussion(chatId, controller.signal)
      .then((data) => { if (!controller.signal.aborted) setDiscussion(data) })
      .catch((err) => { if (!controller.signal.aborted) setError(err.message) })
    return () => controller.abort()
  }, [chatId, revision])

  const linked = Boolean(discussion?.channel_id)
  const verification = discussion?.require_channel_join
  const matches = discussion?.verification_matches
  const name = discussion?.username ? `@${discussion.username}` : discussion?.title
  const target = discussion?.required_channel_chat_id
  const loading = !error && !discussion

  return (
    <div className="admin-page">
      <header className="nm-manager-toolbar">
        <div className="nm-manager-title">
          <span className="nm-manager-mini-icon"><RadioTower size={16} /></span>
          <span><h1>频道联动</h1><small>{group.title} · {chatId}</small></span>
        </div>
        <span role="status" className={linked ? 'badge pass' : 'badge'}>{error ? '读取失败' : loading ? '读取中…' : linked ? '已联动' : '未联动'}</span>
      </header>
      {error && <p className="error-text" role="alert">{error}</p>}
      {discussion && !linked && (
        <section className="section-band">
          <h2>在 Telegram 中关联讨论组</h2>
          <p>打开{verification ? `验证频道 ${target}` : '目标频道'}，进入「编辑 → 讨论」，选择「{group.title}」并确认。返回此页刷新即可。</p>
          <p className="muted">关联前请确认群聊历史适合向频道读者开放。无需在后台登录 Telegram 用户账号。</p>
        </section>
      )}
      <SettingSection title="频道评论区" description="关联后，Telegram 会把频道新帖自动转发并置顶到本群。群内对该帖的回复会显示在频道评论区。">
        <SettingRow
          icon={RefreshCw}
          title="刷新联动状态"
          description={linked ? `${name || '已关联频道'} · ${discussion.channel_id}` : '从 Telegram 读取当前讨论组关系'}
          value="刷新"
          disabled={loading}
          onClick={() => setRevision((value) => value + 1)}
        />
      </SettingSection>
      {discussion && (
        <SettingSection title="入群验证">
          <SettingRow
            icon={ShieldCheck}
            title="入群相关设置"
            description={verification ? `验证目标 · ${target}` : '开启「加入频道」时，须选择本群的联动频道'}
            value={verification ? '已开启' : '已关闭'}
            onClick={onVerification}
          />
        </SettingSection>
      )}
      {linked && verification && matches === false && (
        <p className="error-text" role="alert">验证目标与联动频道不一致，自动放行已暂停。请在「入群相关设置 → 加入频道」中更新验证目标和加入链接，或在 Telegram 中改回原频道。</p>
      )}
      {linked && verification && matches == null && (
        <p className="error-text" role="alert">无法核对验证频道，请检查频道用户名和 Bot 权限。</p>
      )}
      {linked && <p className="muted">如需更换或解除关联，请在 Telegram 的频道讨论设置中操作，然后刷新此页。</p>}
    </div>
  )
}
