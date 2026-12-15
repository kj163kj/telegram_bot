import { useEffect, useState } from 'react'
import { LayoutGrid, Link2, MessageCircle, Pin, Power, RadioTower, RefreshCw } from 'lucide-react'
import { adminApi } from '../../api.js'
import LinkButtonFields, { validButtonUrl } from './LinkButtonFields.jsx'
import { ChoiceRow, SettingRow, SettingSheet } from './SettingSheet.jsx'
import { SettingSection } from './SettingsLayout.jsx'

const columnOptions = [1, 2, 3, 4].map(value => ({ value, label: String(value) }))

export default function DiscussionManager({ chatId, group, canManage }) {
  const [discussion, setDiscussion] = useState(null)
  const [error, setError] = useState('')
  const [revision, setRevision] = useState(0)
  const [saving, setSaving] = useState(false)
  const [editor, setEditor] = useState(null)
  const [pendingClose, setPendingClose] = useState(null)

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
  const settings = discussion?.settings
  const disabled = !canManage || !linked || !settings || saving
  const count = settings?.buttons?.length || 0

  const native = !settings?.enabled
  const commentsOff = !native && settings.comments_enabled === false

  async function save(next, confirmDisableComments = false) {
    setSaving(true)
    setError('')
    try {
      const result = await adminApi.saveDiscussion(chatId, discussion.channel_id, discussion.version, next, confirmDisableComments)
      setDiscussion(current => ({ ...current, settings: result.settings, version: result.version }))
    } finally {
      setSaving(false)
    }
  }

  function editButtons(enable) {
    setEditor({
      ...settings,
      buttons_enabled: enable,
      buttons: count ? settings.buttons : [{ text: '', url: '' }]
    })
  }

  function toggle(key) {
    if (key === 'buttons_enabled' && !count) {
      editButtons(true)
      return
    }
    const next = { ...settings, [key]: !settings[key] }
    if (next.enabled && next.comments_enabled === false && !commentsOff) {
      setPendingClose(next)
      return
    }
    save(next).catch(err => setError(err.message))
  }

  async function saveButtons(draft) {
    const buttons = draft.buttons.map(({ text, url }) => ({ text: text.trim(), url: url.trim() }))
    if (!count && !buttons.length) throw new Error('请至少添加一个按钮')
    if (buttons.some(button => !button.text || !button.url)) throw new Error('请填写按钮文字和跳转链接')
    if (buttons.some(button => !validButtonUrl(button.url))) throw new Error('按钮链接必须使用 http://、https:// 或 tg://')
    await save({ ...draft, buttons, buttons_enabled: draft.buttons_enabled && buttons.length > 0 })
    setEditor(null)
  }

  function switchProps(key) {
    const followsTelegram = native && (key === 'comments_enabled' || key === 'auto_pin')
    const noCopy = key === 'auto_pin' && commentsOff
    const active = !followsTelegram && !noCopy && Boolean(settings?.[key])
    let value = active ? '已开启' : '已关闭'
    if (followsTelegram) value = linked ? '跟随 Telegram' : '暂不可用'
    if (noCopy) value = '不适用'
    return {
      toggle: true, active, value,
      disabled: disabled || noCopy || (key !== 'enabled' && native),
      onClick: () => toggle(key)
    }
  }

  return (
    <div className="admin-page">
      <header className="nm-manager-toolbar">
        <div className="nm-manager-title">
          <span className="nm-manager-mini-icon"><RadioTower size={16} /></span>
          <span><h1>频道联动</h1><small>{group.title} · {chatId}</small></span>
        </div>
        <span role="status" className={linked ? 'badge pass' : 'badge'}>{discussion ? (linked ? '已关联' : '未关联') : loading ? '读取中…' : '读取失败'}</span>
      </header>
      {error && <p className="error-text" role="alert">{error}</p>}
      {discussion && !linked && (
        <section className="section-band">
          <h2>在 Telegram 中关联讨论组</h2>
          <p>打开{verification ? `验证频道 ${target}` : '目标频道'}，进入「编辑 → 讨论」，选择「{group.title}」并确认。返回此页刷新即可。</p>
          <p className="muted">关联前请确认群聊历史适合向频道读者开放。无需在后台登录 Telegram 用户账号。</p>
        </section>
      )}
      <SettingSection title="关联频道">
        <SettingRow
          icon={RefreshCw}
          title="刷新联动状态"
          description={linked ? `${name || '已关联频道'} · ${discussion.channel_id}` : '从 Telegram 读取当前讨论组关系'}
          value="刷新"
          disabled={loading || saving}
          onClick={() => setRevision(value => value + 1)}
        />
      </SettingSection>
      {linked && verification && matches === false && (
        <p className="error-text" role="alert">验证目标 · {target} 与联动频道不一致，自动放行已暂停。请更新验证目标和加入链接，或在 Telegram 中改回原频道。</p>
      )}
      {linked && verification && matches == null && (
        <p className="error-text" role="alert">无法核对验证频道，请检查频道用户名和 Bot 权限。</p>
      )}
      {discussion && (
        <SettingSection title="联动设置" description={!canManage ? '仅超级管理员可以修改联动设置。' : !linked ? '请先关联频道并刷新状态。' : !group.enabled ? '当前群已停用，重新启用群组后设置才会生效。' : '只处理保存后发布的新帖，历史帖子及其置顶保持不变。'}>
          <SettingRow icon={Power} title="启用频道联动" description="关闭后 Bot 停止处理新帖，Telegram 仍会自动转发、置顶并保留评论。" {...switchProps('enabled')} />
          <SettingRow icon={MessageCircle} title="频道评论区"
            description={commentsOff ? 'Bot 会删除新帖在本群的自动转发副本。重新开启仅影响之后的新帖。' : '保留新帖在群内的自动转发副本，群内回复会显示为频道评论。'}
            {...switchProps('comments_enabled')}
          />
          <SettingRow icon={Pin} title="群内自动置顶"
            description={commentsOff ? '评论区关闭后，群内没有可置顶的新帖副本。重新开启评论后会恢复原设置。' : '关闭后 Bot 会取消新转发帖的置顶，需要群内置顶消息权限。'}
            {...switchProps('auto_pin')}
          />
        </SettingSection>
      )}
      {linked && settings && (
        <SettingSection title="频道帖子按钮" description="仅处理新发的单条帖子，跳过相册和已有按钮的帖子。">
          <SettingRow icon={Link2} title="自定义按钮" description="在频道原帖下方添加链接，需要 Bot 有频道编辑消息权限。" {...switchProps('buttons_enabled')} />
          <SettingRow icon={LayoutGrid} title="编辑按钮与布局"
            description={count ? settings.buttons.map(button => button.text).join(' · ') : '设置文字、跳转链接和每行数量'}
            value={count ? `${count} 个 · 每行 ${settings.button_columns} 个` : '未设置'}
            disabled={disabled || !settings.enabled}
            onClick={() => editButtons(!count || settings.buttons_enabled)}
          />
        </SettingSection>
      )}
      {linked && <p className="muted">如需更换或解除关联，请在 Telegram 的频道讨论设置中操作，然后刷新此页。</p>}
      <SettingSheet
        open={Boolean(pendingClose)}
        title="关闭新帖评论区？"
        description={native ? '上次关闭了评论。重新启用联动后，Bot 将继续执行以下操作。' : '仅影响保存后发布的新帖。'}
        confirmText={native ? '启用联动并关闭评论' : '确认关闭评论'}
        onClose={() => setPendingClose(null)}
        onConfirm={async () => {
          await save(pendingClose, true)
          setPendingClose(null)
        }}
        renderFields={() => (
          <div className="section-band">
            <p>Bot 会删除频道新帖在「{group.title}」中的自动转发副本，这些帖子将无法评论或在群内置顶。频道原帖和历史帖子保留。</p>
            <p>删除的副本无法恢复。重新开启评论只对之后的新帖生效。Bot 需要群内删除消息权限。</p>
          </div>
        )}
      />
      <SettingSheet
        open={Boolean(editor)}
        title="编辑频道帖子按钮"
        description="最多 8 个按钮，支持 https://、http:// 和 tg:// 链接。删除全部按钮会关闭此功能。"
        confirmText={editor?.buttons_enabled && !settings?.buttons_enabled ? '保存并开启' : '保存设置'}
        sheetClassName="verification-success-sheet"
        value={editor}
        onClose={() => setEditor(null)}
        onConfirm={saveButtons}
        renderFields={(draft, setDraft) => (
          <div className="verification-success-body">
            <ChoiceRow title="每行按钮数" options={columnOptions} value={draft.button_columns} onChange={button_columns => setDraft({ ...draft, button_columns })} />
            <LinkButtonFields buttons={draft.buttons} columns={draft.button_columns} onChange={buttons => setDraft({ ...draft, buttons })} />
          </div>
        )}
      />
    </div>
  )
}
