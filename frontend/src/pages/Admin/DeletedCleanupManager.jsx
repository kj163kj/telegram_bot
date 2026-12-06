import { useEffect, useState } from 'react'
import { Clock3, Play, UserX } from 'lucide-react'
import { adminApi } from '../../api.js'
import { SettingRow, SettingSheet } from './SettingSheet.jsx'
import SettingsInheritance from './SettingsInheritance.jsx'

const intervalEditor = {
  key: 'deleted_cleanup_interval_hours',
  title: '清理间隔',
  description: '每隔多少小时清理一次，1 至 720 小时',
  type: 'number'
}

const runStatus = { done: '已完成', failed: '失败', running: '进行中', idle: '等待执行' }
const actionLabels = { unban: '移出已移除用户列表', kick: '移出群' }

/**
 * A group's deleted account cleanup: the schedule (global default or this
 * group's own), the latest run and the accounts it cleared. The Telegram
 * user account that finds them is managed in 总设置 → 清理账号; the bot
 * removes them.
 */
export default function DeletedCleanupManager({ chatId = 0, group }) {
  const [values, setValues] = useState({})
  const [overview, setOverview] = useState(null)
  const [editor, setEditor] = useState(null)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [requesting, setRequesting] = useState(false)
  const isGroup = Number(chatId) < 0

  async function loadOverview(signal) {
    if (isGroup) setOverview(await adminApi.deletedCleanup(chatId, signal))
  }

  useEffect(() => {
    setError('')
    setNotice('')
    const controller = new AbortController()
    const fail = (err) => { if (!controller.signal.aborted) setError(err.message) }
    adminApi.groupSettings(chatId, controller.signal).then(setValues).catch(fail)
    loadOverview(controller.signal).catch(fail)
    return () => controller.abort()
  }, [chatId])

  async function persist(next) {
    setError('')
    try {
      await adminApi.saveGroupSettings(chatId, next)
      setValues(next)
      return true
    } catch (err) {
      setError(err.message)
      return false
    }
  }

  async function saveInterval(value) {
    const hours = Number(value)
    if (!Number.isInteger(hours) || hours < 1 || hours > 720) {
      setError('清理间隔必须是 1 至 720 之间的整数小时数')
      return
    }
    if (await persist({ ...values, deleted_cleanup_interval_hours: String(hours) })) setEditor(null)
  }

  async function runNow() {
    if (requesting) return
    setRequesting(true)
    setError('')
    setNotice('')
    try {
      await adminApi.runDeletedCleanup(chatId)
      setNotice('已加入清理队列，约 1 分钟内开始。')
      await loadOverview()
    } catch (err) {
      setError(err.message)
    } finally {
      setRequesting(false)
    }
  }

  const cleanupEnabled = enabled(values.deleted_cleanup_enabled)
  const accountActive = overview?.account?.status === 'active'
  const run = overview?.run

  return (
    <div className="admin-page deleted-cleanup-page">
      <header className="nm-manager-toolbar">
        <div className="nm-manager-title">
          <span className="nm-manager-mini-icon"><UserX size={16} /></span>
          <span>
            <h1>注销账号清理</h1>
            <small>{group?.title || '默认题库'} · {group?.chat_id || 0}</small>
          </span>
        </div>
        <span className={cleanupEnabled ? 'badge pass' : 'badge'}>{cleanupEnabled ? '已开启' : '未启用'}</span>
      </header>

      {error && <p className="error-text">{error}</p>}
      {notice && <p className="muted" role="status">{notice}</p>}
      <SettingsInheritance chatId={chatId} values={values} onChange={setValues} />
      <fieldset disabled={values._version === undefined} style={{ border: 0, padding: 0, margin: 0, minWidth: 0 }}>
        <div className="manager-layout single-column">
          <section className="settings-list">
            <div className="feature-intro compact-intro">
              <div className="feature-icon"><UserX size={30} /></div>
              <h1>{group?.title || '默认题库'}</h1>
              <p>定期清除群里已注销的 Telegram 账号</p>
            </div>
            <SettingRow
              icon={UserX}
              title="定期清理注销账号"
              description="已移除用户列表中的注销账号会被清除，仍在群里的注销账号会被移出"
              value={cleanupEnabled ? '已开启' : '已关闭'}
              toggle
              active={cleanupEnabled}
              onClick={() => persist({ ...values, deleted_cleanup_enabled: cleanupEnabled ? '0' : '1' })}
            />
            <SettingRow
              icon={Clock3}
              title="清理间隔"
              description="两次清理之间相隔的时间"
              value={values.deleted_cleanup_interval_hours ? `${values.deleted_cleanup_interval_hours} 小时` : '未设置'}
              onClick={() => setEditor(intervalEditor)}
            />
            {isGroup && (
              <SettingRow
                icon={Play}
                title="立即清理"
                description={accountActive ? '不等下一次间隔，马上清理这个群' : '清理账号未登录，请超级管理员在 总设置 → 清理账号 中登录'}
                value={requesting ? '正在提交…' : ''}
                disabled={!accountActive || requesting}
                onClick={runNow}
              />
            )}
          </section>
        </div>
      </fieldset>

      {isGroup && overview && (
        <>
          {!accountActive && <p className="error-text" role="status">清理账号未登录：开启后也不会执行，请超级管理员在 总设置 → 清理账号 中登录。</p>}
          <div className="stat-grid deleted-cleanup-stats">
            <Stat label="清理账号" value={accountActive ? overview.account.name || '已登录' : '未登录'} />
            <Stat label="累计清出移除列表" value={overview.totals?.unbanned ?? 0} />
            <Stat label="累计移出群" value={overview.totals?.kicked ?? 0} />
          </div>
          <section className="section-band">
            <h2>最近一次清理</h2>
            {run?.started_at || run?.finished_at ? (
              <div className="table-list">
                <div className="table-row">
                  <div>
                    <strong>{runStatus[run.status] || run.status}{run.requested_at ? ' · 已请求立即清理' : ''}</strong>
                    <small>
                      {run.finished_at ? `完成于 ${formatTime(run.finished_at)}` : `开始于 ${formatTime(run.started_at)}`}
                      {' · '}检查已移除用户 {run.removed_checked} 人、群成员 {run.members_checked} 人
                      {' · '}清出移除列表 {run.unbanned} 个、移出群 {run.kicked} 个
                    </small>
                    {run.last_error && <small className="error-text">{run.last_error}</small>}
                  </div>
                </div>
              </div>
            ) : (
              <p className="muted">{run?.requested_at ? '已请求立即清理，等待执行。' : '还没有执行过清理。'}</p>
            )}
          </section>
          <section className="section-band">
            <h2>清理记录</h2>
            {overview.records?.length ? (
              <div className="table-list">
                {overview.records.map((item) => (
                  <div className="table-row" key={item.id}>
                    <div>
                      <strong>ID {item.user_id} · {actionLabels[item.action] || item.action}</strong>
                      <small>{formatTime(item.created_at)} · {item.status === 'done' ? '成功' : '失败'}{item.error ? ` · ${item.error}` : ''}</small>
                    </div>
                  </div>
                ))}
              </div>
            ) : (
              <p className="muted">暂无记录。</p>
            )}
          </section>
        </>
      )}

      <SettingSheet
        open={!!editor}
        title={editor?.title}
        description={editor?.description}
        type={editor?.type}
        value={editor ? values[editor.key] || '' : ''}
        onClose={() => setEditor(null)}
        onConfirm={saveInterval}
      />
    </div>
  )
}

function Stat({ label, value }) {
  return <div className="stat-card"><span>{label}</span><strong>{value}</strong></div>
}

function enabled(value) {
  return ['1', 'true', 'yes', 'on'].includes(String(value || '0').toLowerCase())
}

// The API sends UTC times without a zone.
function formatTime(value) {
  if (!value) return ''
  const date = new Date(`${value}Z`)
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString('zh-CN', { hour12: false })
}
