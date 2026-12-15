import { Fragment, useEffect, useLayoutEffect, useMemo, useState } from 'react'
import { ArrowLeft, BarChart3, Bot, BrainCircuit, CalendarClock, Globe2, GripVertical, KeyRound, ListChecks, LogOut, Palette, Pin, PinOff, PlugZap, RadioTower, Settings as SettingsIcon, ShieldAlert, ShieldCheck, Terminal, Trash2, UserCog, UserRound, Users, UserX } from 'lucide-react'
import { adminApi, cancelAdminReads } from '../../api.js'
import Login from './Login.jsx'
import Dashboard from './Dashboard.jsx'
import Settings from './Settings.jsx'
import DiscussionManager from './DiscussionManager.jsx'
import GroupManager from './GroupManager.jsx'
import KeywordManager from './KeywordManager.jsx'
import SpamFilterManager from './SpamFilterManager.jsx'
import GroupBotAdminsManager from './GroupBotAdminsManager.jsx'
import CommandManager from './CommandManager.jsx'
import UserManager from './UserManager.jsx'
import ScheduledRestrictionManager from './ScheduledRestrictionManager.jsx'
import ProfileManager from './ProfileManager.jsx'
import LeaveSettingsManager from './LeaveSettingsManager.jsx'
import DeletedCleanupManager from './DeletedCleanupManager.jsx'
import MessageControlManager from './MessageControlManager.jsx'
import BulkSettings from './BulkSettings.jsx'
import SwipeRow from './SwipeRow.jsx'
import useDraftProtection from './useDraftProtection.js'
import InitialSetup from './InitialSetup.jsx'
import { RequestProgress, useDelayedFlag } from './RequestProgress.jsx'

function navigateAdmin(path) {
  const separator = path.includes('?') ? '&' : '?'
  window.location.replace(`${path}${separator}__nm=${Date.now()}`)
}

const groupFeatures = [
  { key: 'dashboard', label: '数据', description: '查看审核状态、待审申请和日志', icon: BarChart3 },
  { key: 'keywords', label: '关键词', description: '检测违规内容并自动处罚', icon: ShieldAlert },
  { key: 'commands', label: '指令管理', description: '管理 /mute 等群内命令', icon: Terminal },
  { key: 'scheduled_restrictions', label: '定时限制', description: '按时间段限制群成员可发送类型', icon: CalendarClock },
  { key: 'message_control', label: '消息管控', description: '自动删除与发言频率限制', icon: ShieldAlert },
  { key: 'spam_filter', label: 'AI识别', description: '识别广告、骚扰及其他违规信息', icon: BrainCircuit },
  { key: 'bot_admins', label: '群组管理员', description: '配置群级通知接收人', icon: UserCog },
  { key: 'discussion', label: '频道联动', description: '自动置顶频道新帖并开放评论区', icon: RadioTower },
  { key: 'rules', label: '入群相关设置', description: '配置当前群验证流程与题库', icon: ShieldCheck },
  { key: 'leave_settings', label: '退群相关设置', description: '退群提醒与重新入群限制', icon: LogOut },
  { key: 'deleted_cleanup', label: '注销账号清理', description: '定期清除已注销的账号', icon: UserX }
]

const rootSections = [
  { key: 'groups', label: '管理群', description: '选择群并管理功能', icon: Users },
  { key: 'users', label: '用户管理', description: '管理员与群授权', icon: UserCog },
  { key: 'settings', label: '总设置', description: 'Bot Token 与全局密钥', icon: SettingsIcon }
]

const settingsFeatures = [
  { key: 'bulk', label: '批量配置', description: '逐群预览与恢复默认值', icon: ListChecks },
  { key: 'appearance', label: '个性化', description: 'Logo / 名称 / 字体', icon: Palette },
  { key: 'system', label: '系统配置', description: 'Bot Token / Telegram API / 清理账号', icon: KeyRound },
  { key: 'telegram_proxy', label: 'Telegram 代理', description: 'HTTP / SOCKS5', icon: PlugZap },
  { key: 'self_delete', label: '自删功能', description: '机器人消息定时删除', icon: Trash2 },
  { key: 'group_guard', label: '防拉群', description: '新群加入与超级管理员审批', icon: ShieldAlert },
  { key: 'captcha', label: '人机验证', description: 'Turnstile / reCAPTCHA / hCaptcha', icon: ShieldCheck },
  { key: 'ai_models', label: 'AI模型', description: 'OpenAI / Anthropic', icon: BrainCircuit }
]

const GROUP_ORDER_KEY = 'admin_group_order_v1'
const PINNED_GROUPS_KEY = 'admin_pinned_groups_v1'

export default function Admin({ appearance, onAppearanceChange }) {
  useDraftProtection()
  const [pendingRequests, setPendingRequests] = useState(0)
  const busyVisible = useDelayedFlag(pendingRequests > 0, 150)
  const [token, setToken] = useState(localStorage.getItem('admin_token'))
  const [showLogin, setShowLogin] = useState(() => (
    !localStorage.getItem('admin_token') || window.location.pathname === '/admin/login'
  ))
  const [currentUser, setCurrentUser] = useState(null)
  const [setupState, setSetupState] = useState(null)
  const [rootSection, setRootSection] = useState('groups')
  const [feature, setFeature] = useState(null)
  const [groupDrilled, setGroupDrilled] = useState(false)
  const [groups, setGroups] = useState([])
  const [chatId, setChatId] = useState(null)
  const [groupOrder, setGroupOrder] = useState(() => readStoredList(GROUP_ORDER_KEY))
  const [pinnedGroups, setPinnedGroups] = useState(() => readStoredList(PINNED_GROUPS_KEY))
  const [draggedGroupId, setDraggedGroupId] = useState(null)
  const [groupStatusUpdates, setGroupStatusUpdates] = useState({})
  const [swipedGroupId, setSwipedGroupId] = useState(null)
  const [error, setError] = useState('')

  useLayoutEffect(() => () => cancelAdminReads(), [rootSection, feature, chatId])

  const isSuperAdmin = currentUser?.role === 'super_admin'
  const visibleRootSections = isSuperAdmin ? rootSections : rootSections.filter((item) => !['settings', 'users'].includes(item.key))
  const visibleSettingsFeatures = isSuperAdmin ? settingsFeatures : []

  useEffect(() => {
    const report = (event) => {
      if (!/^\/api\/admin\/groups\/[^/]+\/status$/.test(event.detail.path)) setError(event.detail.message)
    }
    const pending = (event) => setPendingRequests(event.detail)
    window.addEventListener('api-error', report)
    window.addEventListener('api-pending', pending)
    return () => { window.removeEventListener('api-error', report); window.removeEventListener('api-pending', pending) }
  }, [])

  useEffect(() => {
    if (!token) {
      setCurrentUser(null)
      setSetupState(null)
      return
    }
    adminApi.me()
      .then((data) => setCurrentUser(data.user || null))
      .catch(() => {
        localStorage.removeItem('admin_token')
        setToken(null)
      setCurrentUser(null)
      setShowLogin(true)
        navigateAdmin('/admin/login')
      })
    adminApi.groups()
      .then((data) => {
        const items = data.items || []
        setGroups(items)
        if (items.length && chatId === null) {
          const firstRealGroup = items.find((item) => Number(item.chat_id) !== 0)
          setChatId(Number((firstRealGroup || items[0]).chat_id))
        }
      })
      .catch((err) => setError(err.message))
  }, [token])

  useEffect(() => {
    if (!token || !currentUser) return
    if (currentUser.role !== 'super_admin') {
      setSetupState({ required: false, values: {} })
      return
    }
    adminApi.setupStatus()
      .then((data) => setSetupState({ required: Boolean(data.setup_required), values: { ...data.values, has_secret: data.has_secret || {} } }))
      .catch((err) => setError(err.message))
  }, [token, currentUser])

  useEffect(() => {
    if (!isSuperAdmin && ['settings', 'users'].includes(rootSection)) {
      setRootSection('groups')
      setFeature(null)
    }
  }, [isSuperAdmin, rootSection])

  const selectedGroup = groups.find((item) => Number(item.chat_id) === Number(chatId))
  const orderedGroups = useMemo(() => sortGroups(groups, groupOrder, pinnedGroups), [groups, groupOrder, pinnedGroups])
  const activeFeature = groupFeatures.find((item) => item.key === feature)
  const activeSettingsFeature = visibleSettingsFeatures.find((item) => item.key === feature)
  const hasFeaturePane = rootSection === 'settings' ? !!activeSettingsFeature : rootSection === 'groups' ? !!activeFeature : false
  const ActiveFeatureIcon = rootSection === 'settings' ? activeSettingsFeature?.icon || SettingsIcon : activeFeature?.icon || Users
  const rightTitle = rootSection === 'settings' ? activeSettingsFeature?.label || '总设置' : activeFeature?.label || '群功能'
  const rightDescription = rootSection === 'settings' ? activeSettingsFeature?.description || '全局配置' : selectedGroup?.title || '选择群'
  const pinnedSet = useMemo(() => new Set(pinnedGroups), [pinnedGroups])

  if (!token || showLogin) {
    return <Login appearance={appearance} onLogin={(value, user) => {
      setToken(value)
      setShowLogin(false)
      if (user) setCurrentUser(user)
      history.replaceState(null, '', '/admin')
    }} />
  }

  if (currentUser?.role === 'super_admin' && setupState?.required) {
    return (
      <InitialSetup
        user={currentUser}
        values={setupState.values}
        onComplete={(data) => {
          localStorage.setItem('admin_token', data.access_token)
          setToken(data.access_token)
          setCurrentUser(data.user || currentUser)
          setSetupState({ required: false, values: {} })
          navigateAdmin('/admin')
        }}
      />
    )
  }

  async function logout() {
    try { await adminApi.logout() } catch (err) { if (err.status !== 401) { window.alert(err.message); return } }
    localStorage.removeItem('admin_token')
    setToken(null)
    setCurrentUser(null)
    setSetupState(null)
    setGroups([])
    setGroupStatusUpdates({})
    setChatId(null)
    setFeature(null)
    setGroupDrilled(false)
    setShowLogin(true)
    navigateAdmin('/admin/login')
  }

  function saveGroupOrder(nextOrder) {
    setGroupOrder(nextOrder)
    localStorage.setItem(GROUP_ORDER_KEY, JSON.stringify(nextOrder))
  }

  function savePinnedGroups(nextPinned) {
    setPinnedGroups(nextPinned)
    localStorage.setItem(PINNED_GROUPS_KEY, JSON.stringify(nextPinned))
  }

  function togglePinned(chatIdValue) {
    const id = String(chatIdValue)
    const nextPinned = pinnedSet.has(id) ? pinnedGroups.filter((item) => item !== id) : [...pinnedGroups, id]
    savePinnedGroups(nextPinned)
  }

  function moveGroup(targetIdValue) {
    const sourceId = String(draggedGroupId || '')
    const targetId = String(targetIdValue)
    if (!sourceId || sourceId === targetId) return

    const visibleIds = orderedGroups.map((group) => String(group.chat_id))
    const from = visibleIds.indexOf(sourceId)
    const to = visibleIds.indexOf(targetId)
    if (from < 0 || to < 0) return

    const nextIds = [...visibleIds]
    const [moved] = nextIds.splice(from, 1)
    nextIds.splice(to, 0, moved)

    const known = new Set(nextIds)
    const missing = groupOrder.filter((id) => !known.has(id))
    saveGroupOrder([...nextIds, ...missing])
  }

  async function toggleGroupStatus(group) {
    const { chat_id: id, enabled, status_locked: statusLocked } = group
    if (Number(id) === 0 || (!enabled && statusLocked) || groupStatusUpdates[id]?.saving) return

    setGroupStatusUpdates((updates) => ({ ...updates, [id]: { saving: true } }))
    try {
      const result = await adminApi.setGroupStatus(id, !enabled)
      setGroups((items) => items.map((item) => item.chat_id === id ? {
        ...item,
        enabled: Number(result.enabled ?? !enabled),
        status_locked: result.status_locked ?? item.status_locked
      } : item))
      setGroupStatusUpdates((updates) => {
        const next = { ...updates }
        delete next[id]
        return next
      })
    } catch (err) {
      setGroupStatusUpdates((updates) => ({ ...updates, [id]: { error: err.message } }))
    }
  }

  // The bot leaves a group: swipe the group left in the list and press 退出.
  // Its approval is withdrawn at once and the bot leaves in the background;
  // adding it back needs approval again.
  async function leaveGroup(group) {
    const id = group.chat_id
    if (groupStatusUpdates[id]?.saving) return
    if (!window.confirm(`确定让 Bot 退出「${group.title || id}」？\n退出后这个群的所有功能立即停止；以后再把 Bot 拉进来需要超级管理员重新审批。`)) return
    setGroupStatusUpdates((updates) => ({ ...updates, [id]: { saving: true } }))
    try {
      await adminApi.leaveGroup(id)
      setGroups((items) => items.map((item) => item.chat_id === id ? { ...item, enabled: 0, status_locked: true } : item))
      setSwipedGroupId(null)
      setGroupStatusUpdates((updates) => {
        const next = { ...updates }
        delete next[id]
        return next
      })
    } catch (err) {
      setGroupStatusUpdates((updates) => ({ ...updates, [id]: { error: err.message } }))
    }
  }

  function renderGroupItem(group) {
    const isDefault = Number(group.chat_id) === 0
    const statusLocked = !group.enabled && Boolean(group.status_locked)
    const { saving, error: statusError } = groupStatusUpdates[group.chat_id] || {}
    const statusText = statusLocked ? '不可启用' : group.enabled ? '已启用' : '已停用'
    const row = (
      <div
        className={Number(group.chat_id) === Number(chatId) ? 'group-link sortable-group-link active' : 'group-link sortable-group-link'}
        key={group.chat_id}
        draggable
        onDragStart={(event) => {
          setDraggedGroupId(String(group.chat_id))
          event.dataTransfer.effectAllowed = 'move'
          event.dataTransfer.setData('text/plain', String(group.chat_id))
        }}
        onDragOver={(event) => {
          if (draggedGroupId) event.preventDefault()
        }}
        onDrop={(event) => {
          event.preventDefault()
          moveGroup(group.chat_id)
        }}
        onDragEnd={() => setDraggedGroupId(null)}
      >
        <button
          className="group-main-button"
          type="button"
          onClick={() => {
            setChatId(Number(group.chat_id))
            setFeature(null)
            setGroupDrilled(true)
          }}
        >
          <GripVertical className="group-drag-icon" size={14} />
          <span className="group-avatar">{groupInitial(group.title || group.chat_id)}</span>
          <span>
            <strong>{group.title || group.chat_id}</strong>
            <small aria-live="polite">{saving ? '正在保存…' : statusText} · {group.chat_id}</small>
          </span>
        </button>
        {!isDefault && (
          <button
            className="group-status-button"
            type="button"
            role="switch"
            aria-label={`群组状态：${group.title || group.chat_id}`}
            aria-checked={!!group.enabled}
            title={statusLocked ? '此群当前不可启用' : group.enabled ? '停用群组' : '启用群组'}
            disabled={saving || statusLocked}
            onClick={() => toggleGroupStatus(group)}
          >
            <span aria-hidden="true" className={group.enabled ? 'nm-switch active' : 'nm-switch'}><i /></span>
          </button>
        )}
        <button
          className={pinnedSet.has(String(group.chat_id)) ? 'group-pin-button active' : 'group-pin-button'}
          type="button"
          title={pinnedSet.has(String(group.chat_id)) ? '取消置顶' : '置顶'}
          onClick={() => togglePinned(group.chat_id)}
        >
          {pinnedSet.has(String(group.chat_id)) ? <PinOff size={14} /> : <Pin size={14} />}
        </button>
        {statusError && <p className="group-status-error error-text" role="alert">{statusError}</p>}
      </div>
    )
    const swipeId = String(group.chat_id)
    return (
      <SwipeRow
        key={group.chat_id}
        enabled={isSuperAdmin && !isDefault}
        open={swipedGroupId === swipeId}
        onOpenChange={(value) => setSwipedGroupId((current) => value ? swipeId : current === swipeId ? null : current)}
        actionLabel={saving ? '退出中…' : '退出'}
        actionTitle={`让 Bot 退出 ${group.title || group.chat_id}`}
        actionBusy={saving}
        onAction={() => leaveGroup(group)}
      >
        {row}
      </SwipeRow>
    )
  }

  const shellClassName = [
    'admin-shell',
    'tri-pane-shell',
    hasFeaturePane ? 'has-feature-pane' : '',
    rootSection === 'users' ? 'users-mode' : '',
    rootSection === 'profile' ? 'profile-mode' : ''
  ].filter(Boolean).join(' ')

  return (
    <main className={shellClassName}>
      {/* Mobile top header bar */}
      <header className="admin-mobile-top-bar">
        <span className="admin-mobile-top-logo">
          {appearance?.site_logo_url ? <img alt="" src={appearance.site_logo_url} /> : <Bot size={22} />}
        </span>
        <strong className="admin-mobile-top-title">{appearance?.site_name || 'nmVerify'}</strong>
        <button className="admin-mobile-top-user" type="button" onClick={() => { setRootSection('profile'); setFeature(null); setGroupDrilled(false); }}>
          {currentUser?.username ? `@${currentUser.username}` : <UserRound size={18} />}
        </button>
      </header>

      <aside className="root-pane">
        <div className="admin-brand">
          <span className="brand-mark">
            {appearance?.site_logo_url ? <img alt="" src={appearance.site_logo_url} /> : <Bot size={22} />}
          </span>
          <div>
            <h1>{appearance?.site_name || 'nmVerify'}</h1>
            <small>Telegram Join Guard</small>
          </div>
        </div>
        <nav className="root-section-list">
          {visibleRootSections.map((item) => {
            const Icon = item.icon
            return (
              <button
                className={rootSection === item.key ? 'nav-button mobile-tab active' : 'nav-button mobile-tab'}
                key={item.key}
                onClick={() => {
                  setRootSection(item.key)
                  setFeature(null)
                  setGroupDrilled(false)
                }}
              >
                <Icon size={18} />
                <span>
                  <strong>{item.label}</strong>
                  <small>{item.description}</small>
                </span>
              </button>
            )
          })}
          <button
            className={rootSection === 'profile' ? 'nav-button mobile-tab mobile-root-item active' : 'nav-button mobile-tab mobile-root-item'}
            type="button"
            onClick={() => {
              setRootSection('profile')
              setFeature(null)
              setGroupDrilled(false)
            }}
          >
            <UserRound size={18} />
            <span>
              <strong>个人资料</strong>
              <small>{currentUser?.username || '当前账号'}</small>
            </span>
          </button>
        </nav>
        <div className="root-account-actions">
          <button
            className={rootSection === 'profile' ? 'nav-button profile-nav active' : 'nav-button profile-nav'}
            type="button"
            onClick={() => {
              setRootSection('profile')
              setFeature(null)
              setGroupDrilled(false)
            }}
          >
            <UserRound size={18} />
            <span>
              <strong>个人资料</strong>
              <small>{currentUser?.username || '当前账号'}</small>
            </span>
          </button>
          <button className="nav-button logout" onClick={logout}>
            <LogOut size={18} />
            <span>
              <strong>退出</strong>
              <small>结束当前会话</small>
            </span>
          </button>
        </div>
      </aside>

      <aside className="object-pane">
        {rootSection === 'groups' ? (
          groupDrilled && selectedGroup ? (
            <>
              <header className="pane-header group-feature-header">
                <button className="pane-back-button" type="button" onClick={() => {
                  setGroupDrilled(false)
                  setFeature(null)
                }} title="返回群列表">
                  <ArrowLeft size={16} />
                </button>
                <div>
                  <strong>{selectedGroup.title || selectedGroup.chat_id}</strong>
                  <small>选择功能 · {selectedGroup.enabled ? '已启用' : '已停用'}</small>
                </div>
              </header>
              <section className="object-feature-list drilled-feature-list">
                {groupFeatures.map((item) => {
                  if (item.key === 'discussion' && Number(chatId) >= 0) return null
                  const Icon = item.icon
                  return (
                    <button
                      className={feature === item.key ? 'group-link object-feature-button active' : 'group-link object-feature-button'}
                      key={item.key}
                      onClick={() => setFeature(item.key)}
                    >
                      <span className="group-avatar"><Icon size={16} /></span>
                      <span>
                        <strong>{item.label}</strong>
                        <small>{item.description}</small>
                      </span>
                    </button>
                  )
                })}
              </section>
            </>
          ) : (
            <>
              <header className="pane-header">
                <span className="pane-icon"><Users size={18} /></span>
                <div>
                  <strong>选择群</strong>
                  <small>{groups.length} 个对象</small>
                </div>
              </header>
              {error && <p className="error-text">{error}</p>}
              <section className="groups-list object-list">
                {groupSections(orderedGroups, pinnedSet).map((section) => (
                  <Fragment key={section.key}>
                    {section.title && <strong className="group-section-divider">{section.title}</strong>}
                    {section.items.map(renderGroupItem)}
                  </Fragment>
                ))}
              </section>
            </>
          )
        ) : rootSection === 'users' ? (
          <div className="object-pane-users">
            <header className="pane-header">
              <span className="pane-icon"><UserCog size={18} /></span>
              <div>
                <strong>用户管理</strong>
                <small>管理员与群授权</small>
              </div>
            </header>
            <UserManager embedded />
          </div>
        ) : rootSection === 'profile' ? (
          <div className="object-pane-profile">
            <header className="pane-header profile-pane-header">
              <span className="pane-icon"><UserRound size={18} /></span>
              <div>
                <strong>个人资料</strong>
                <small>登录与安全</small>
              </div>
              <button className="mobile-profile-logout" type="button" onClick={logout} title="退出登录" aria-label="退出登录">
                <LogOut size={18} />
              </button>
            </header>
            <ProfileManager
              user={currentUser}
              onSessionChange={(data) => {
                if (data.access_token) setToken(data.access_token)
                if (data.user) setCurrentUser(data.user)
              }}
            />
          </div>
        ) : (
          <>
            <header className="pane-header">
              <span className="pane-icon"><Globe2 size={18} /></span>
              <div>
                <strong>全局</strong>
                <small>不绑定具体群</small>
              </div>
            </header>
            <section className="settings-list">
              {visibleSettingsFeatures.map((item) => {
                const Icon = item.icon
                return (
                  <button
                    className={feature === item.key ? 'group-link active' : 'group-link'}
                    key={item.key}
                    onClick={() => setFeature(item.key)}
                  >
                    <span className="group-avatar"><Icon size={16} /></span>
                    <span>
                      <strong>{item.label}</strong>
                      <small>{item.description}</small>
                    </span>
                  </button>
                )
              })}
            </section>
          </>
        )}
      </aside>

      {hasFeaturePane && <section className="feature-pane">
        <header className="admin-topbar">
          <button
            className="mobile-feature-back"
            type="button"
            onClick={() => setFeature(null)}
            title="返回功能列表"
            aria-label="返回功能列表"
          >
            <ArrowLeft size={18} />
          </button>
          <div className="feature-badge"><ActiveFeatureIcon size={22} /></div>
          <div>
            <span>{rightDescription}</span>
            <h2>{rightTitle}</h2>
          </div>
          <strong>{rootSection === 'settings' ? '全局' : selectedGroup?.enabled ? '已启用' : '已停用'}</strong>
        </header>

        <section className="nm-feature-header">
          <div className="nm-feature-icon"><ActiveFeatureIcon size={36} /></div>
          <div className="nm-feature-text">
            <h1>{rightTitle}</h1>
            <p>{rootSection === 'settings' ? settingsSubtitle(feature) : featureSubtitle(feature, selectedGroup)}</p>
          </div>
        </section>

        <div className="feature-stage-wrap">
          <fieldset className={busyVisible ? 'admin-stage is-busy-visible' : 'admin-stage'} disabled={pendingRequests > 0} style={{ border: 0, margin: 0, minWidth: 0 }} aria-busy={pendingRequests > 0}>
            {rootSection === 'settings' && feature === 'bulk' && <BulkSettings groups={groups} />}
            {rootSection === 'settings' && feature !== 'bulk' && <Settings key={`settings-${feature}`} section={feature} onAppearanceChange={onAppearanceChange} />}
            {rootSection === 'groups' && feature === 'dashboard' && <Dashboard key={chatId} chatId={chatId || 0} group={selectedGroup} currentUser={currentUser} />}
            {rootSection === 'groups' && feature === 'keywords' && <KeywordManager key={chatId} chatId={chatId || 0} group={selectedGroup} />}
            {rootSection === 'groups' && feature === 'commands' && <CommandManager key={chatId} chatId={chatId || 0} group={selectedGroup} />}
            {rootSection === 'groups' && feature === 'scheduled_restrictions' && <ScheduledRestrictionManager key={chatId} chatId={chatId || 0} group={selectedGroup} />}
            {rootSection === 'groups' && feature === 'message_control' && <MessageControlManager key={chatId} chatId={chatId || 0} group={selectedGroup} />}
            {rootSection === 'groups' && feature === 'spam_filter' && <SpamFilterManager key={chatId} chatId={chatId || 0} group={selectedGroup} />}
            {rootSection === 'groups' && feature === 'bot_admins' && <GroupBotAdminsManager key={chatId} chatId={chatId || 0} group={selectedGroup} />}
            {rootSection === 'groups' && feature === 'leave_settings' && <LeaveSettingsManager key={chatId} chatId={chatId || 0} group={selectedGroup} />}
            {rootSection === 'groups' && feature === 'deleted_cleanup' && <DeletedCleanupManager key={chatId} chatId={chatId || 0} group={selectedGroup} />}
            {rootSection === 'groups' && feature === 'discussion' && Number(chatId) < 0 && (
              <DiscussionManager key={chatId} chatId={chatId} group={selectedGroup} canManage={isSuperAdmin} onVerification={() => setFeature('rules')} />
            )}
            {rootSection === 'groups' && feature === 'rules' && (
              <GroupManager
                key={chatId}
                chatId={chatId || 0}
                group={selectedGroup}
                statusUpdate={groupStatusUpdates[chatId]}
                onToggleGroup={() => toggleGroupStatus(selectedGroup)}
              />
            )}
          </fieldset>
          <fieldset className={busyVisible ? 'feature-modal-root is-busy-visible' : 'feature-modal-root'} id="admin-feature-modal-root" disabled={pendingRequests > 0} style={{ border: 0, margin: 0, padding: 0, minWidth: 0 }} />
        </div>
      </section>}
      {!hasFeaturePane && (rootSection === 'groups' || rootSection === 'settings') && (
        <section className="feature-pane-placeholder" aria-hidden="true">
          <span className="feature-pane-placeholder-icon">{rootSection === 'settings' ? <SettingsIcon size={22} /> : groupDrilled ? <ListChecks size={22} /> : <Users size={22} />}</span>
          <strong>{rootSection === 'settings' ? '选择一项设置' : groupDrilled ? '选择一个功能' : '选择一个群组'}</strong>
          <small>{rootSection === 'settings' ? '从左侧列表选择要查看或修改的全局设置。' : groupDrilled ? '从左侧列表选择要查看或配置的功能。' : '左侧列出了 Bot 所在的群组，选中后可以查看和配置它的功能。'}</small>
        </section>
      )}
      {!hasFeaturePane && <div className="feature-modal-root" id="admin-feature-modal-root" />}
      <RequestProgress active={pendingRequests > 0} />
    </main>
  )
}

function readStoredList(key) {
  try {
    const value = JSON.parse(localStorage.getItem(key) || '[]')
    return Array.isArray(value) ? value.map(String) : []
  } catch {
    return []
  }
}

function sortGroups(groups, order, pinned) {
  const orderMap = new Map(order.map((id, index) => [String(id), index]))
  const pinnedSet = new Set(pinned.map(String))
  const withFallbackOrder = groups.map((group, index) => ({
    group,
    id: String(group.chat_id),
    fallback: index
  }))

  const byCustomOrder = (left, right) => {
    const leftOrder = orderMap.has(left.id) ? orderMap.get(left.id) : order.length + left.fallback
    const rightOrder = orderMap.has(right.id) ? orderMap.get(right.id) : order.length + right.fallback
    return leftOrder - rightOrder
  }

  return [
    ...withFallbackOrder.filter((item) => pinnedSet.has(item.id)).sort(byCustomOrder),
    ...withFallbackOrder.filter((item) => !pinnedSet.has(item.id)).sort(byCustomOrder)
  ].map((item) => item.group)
}

function groupSections(groups, pinnedSet) {
  const pinned = groups.filter((group) => pinnedSet.has(String(group.chat_id)))
  const normal = groups.filter((group) => !pinnedSet.has(String(group.chat_id)))
  if (!pinned.length) {
    return [{ key: 'groups', title: '', items: normal }]
  }
  return [
    { key: 'pinned', title: '置顶', items: pinned },
    { key: 'groups', title: normal.length ? '群组' : '', items: normal }
  ].filter((section) => section.items.length)
}

function groupInitial(value) {
  const text = String(value || '').trim()
  if (!text) return '群'
  if (/^-?\d+$/.test(text)) return '#'
  return text.slice(0, 1).toUpperCase()
}

function featureSubtitle(feature, group) {
  const name = group?.title || '当前群'
  return {
    dashboard: `查看 ${name} 的待审申请、审核结果、验证记录和日志。`,
    keywords: `检测 ${name} 的违规关键词或正则内容，并自动执行禁言、踢出或封禁。`,
    commands: `配置 ${name} 的群内管理指令，例如 /mute 是否启用、普通群员是否可用。`,
    scheduled_restrictions: `按时间段自动限制 ${name} 的普通成员发送权限，执行时通过 Telegram API 修改群默认权限。`,
    message_control: '管理消息删除、指令清理与发言频率限制。',
    spam_filter: `使用 AI 识别 ${name} 的广告、诈骗、博彩等骚扰内容，并按类型处罚。`,
    bot_admins: `维护 ${name} 的群级 Bot 管理员，供 AI 识别和后续功能发送人工确认通知。`,
    leave_settings: `配置 ${name} 的主动退群提醒，以及退群后的临时或永久封禁规则。`,
    deleted_cleanup: `定期清除 ${name} 已移除用户列表和成员中已注销的 Telegram 账号。`,
    discussion: `将 ${name} 设为频道的讨论组，自动置顶新帖并接收评论。`,
    rules: `配置 ${name} 的验证模式、冷却时间、须知、群内提示和题库。`
  }[feature] || name
}

function settingsSubtitle(feature) {
  return {
    bulk: '恢复所选群的默认配置',
    appearance: '自定义后台和验证页的 Logo、网站名称与全局字体。',
    system: '配置 Bot Token、公开站点地址和 Telegram API，并管理清理账号和本地 Bot API。',
    telegram_proxy: '配置服务端向 Telegram 发送请求时使用的代理。',
    self_delete: '最高优先级的全局消息自删规则，机器人发送后按设定时间删除。',
    group_guard: '限制 Bot 被添加到新群，并由超级管理员在私聊或后台处理待审批群组。',
    captcha: '选择人机验证服务并填写密钥。保存前需要用新配置完成一次验证，通过后才会用于入群申请。',
    ai_models: '审核模型与调用限额'
  }[feature] || '修改跨群安全配置，所有群即时读取数据库配置。'
}
