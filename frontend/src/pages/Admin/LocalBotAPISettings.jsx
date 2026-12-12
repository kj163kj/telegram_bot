import { useEffect, useState } from 'react'
import { Power, RadioTower } from 'lucide-react'
import { adminApi } from '../../api.js'
import { SettingRow } from './SettingSheet.jsx'
import { SettingSection } from './SettingsLayout.jsx'

// The local Bot API server (系统配置 → 本地 Bot API): the bot runs
// Telegram's own Bot API server next to itself and talks to its data centre
// directly instead of through api.telegram.org. It uses the Telegram API
// shared with the cleanup account and stays off until that is set.
export default function LocalBotAPISettings({ values, appConfigured, onToggle }) {
  const [state, setState] = useState(null)
  const [error, setError] = useState('')
  const enabled = String(values.local_bot_api_enabled || '0') === '1'

  useEffect(() => {
    let stopped = false
    async function load() {
      try {
        const data = await adminApi.telegramTransport()
        if (!stopped) { setState(data); setError('') }
      } catch (err) {
        if (!stopped) setError(err.message)
      }
    }
    load()
    // The switch takes a little while; follow it while the page is open.
    const timer = setInterval(load, 5000)
    return () => { stopped = true; clearInterval(timer) }
  }, [])

  const local = state?.transport === 'local'
  const pending = state && enabled !== local
  const routeText = !state ? '读取中…' : local ? '本地 Bot API 服务器' : '官方服务器 api.telegram.org'

  const switching = pending && (enabled ? '正在切换到本地服务器，约需一分钟' : '正在切回官方服务器；官方服务器在切走后 10 分钟内拒绝登录，期间机器人可能收不到消息')

  return (
    <SettingSection title="本地 Bot API" description={switching || undefined}>
      {error && <p className="error-text system-config-error">{error}</p>}
      <SettingRow
        icon={Power}
        title="启用本地 Bot API"
        description={appConfigured ? '启用后机器人改为直连所属数据中心' : '先填写上方的 Telegram API'}
        value={enabled ? '已启用' : '已停用'}
        toggle
        active={enabled}
        disabled={!enabled && !appConfigured}
        onClick={onToggle}
      />
      <SettingRow icon={RadioTower} title="当前线路" description={state?.switched_at ? `上次切换：${formatTime(state.switched_at)}` : '尚未切换过'} value={routeText} />
      {state?.last_error && <p className="error-text system-config-error" role="status">最近错误：{state.last_error}</p>}
    </SettingSection>
  )
}

function formatTime(value) {
  const date = new Date(String(value).replace(' ', 'T') + (String(value).endsWith('Z') ? '' : 'Z'))
  return Number.isNaN(date.getTime()) ? String(value) : date.toLocaleString('zh-CN', { hour12: false })
}
