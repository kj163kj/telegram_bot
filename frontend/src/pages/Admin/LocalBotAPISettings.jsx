import { useEffect, useState } from 'react'
import { Hash, KeyRound, Power, RadioTower } from 'lucide-react'
import { adminApi } from '../../api.js'
import { SettingRow } from './SettingSheet.jsx'
import { SettingSection } from './SettingsLayout.jsx'

// The local Bot API server: the bot runs Telegram's own Bot API server next
// to itself and talks to its data centre directly instead of through
// api.telegram.org. Off until an api_id and api_hash are saved.
export default function LocalBotAPISettings({ values, onEdit, onToggle }) {
  const [state, setState] = useState(null)
  const [error, setError] = useState('')
  const enabled = String(values.local_bot_api_enabled || '0') === '1'
  const hasHash = Boolean(values.has_secret?.local_bot_api_hash)
  const hasID = Boolean(String(values.local_bot_api_id || '').trim())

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

  return (
    <>
      {error && <p className="error-text">{error}</p>}
      <SettingSection title="当前线路" description={pending ? (enabled ? '正在切换到本地服务器，约需一分钟' : '正在切回官方服务器；官方服务器在切走后 10 分钟内拒绝登录，期间机器人可能收不到消息') : undefined}>
        <SettingRow icon={RadioTower} title="机器人请求与消息接收" description={state?.switched_at ? `上次切换：${formatTime(state.switched_at)}` : '尚未切换过'} value={routeText} />
        {state?.last_error && <p className="error-text local-bot-api-error" role="status">最近错误：{state.last_error}</p>}
      </SettingSection>
      <SettingSection title="本地 Bot API">
        <SettingRow
          icon={Power}
          title="启用本地 Bot API"
          description={hasID && hasHash ? '启用后机器人改为直连所属数据中心' : '先填写 api_id 和 api_hash'}
          value={enabled ? '已启用' : '已停用'}
          toggle
          active={enabled}
          disabled={!enabled && !(hasID && hasHash)}
          onClick={onToggle}
        />
        <SettingRow
          icon={Hash}
          title="api_id"
          description="在 my.telegram.org 申请的应用 ID"
          value={hasID ? values.local_bot_api_id : '未设置'}
          onClick={() => onEdit({ key: 'local_bot_api_id', title: 'api_id', description: '在 https://my.telegram.org/apps 申请的应用 ID（纯数字）。启用状态下保存会先向 Telegram 校验。', type: 'number' })}
        />
        <SettingRow
          icon={KeyRound}
          title="api_hash"
          description="与 api_id 配套的 32 位密钥，保存后不再显示"
          value={hasHash ? '已配置' : '未设置'}
          onClick={() => onEdit({ key: 'local_bot_api_hash', title: 'api_hash', description: '32 位十六进制字符。保存后只显示“已配置”，不会再显示内容。启用状态下保存会先向 Telegram 校验。', type: 'text' })}
        />
      </SettingSection>
      <section className="section-band">
        <h2>说明</h2>
        <ul className="local-bot-api-notes">
          <li>启用后，机器人在本机运行 Telegram 官方的 Bot API 服务器，通过 MTProto 直连机器人所属的数据中心，请求和消息不再绕经 api.telegram.org。</li>
          <li>切换时机器人会先退出官方服务器；官方服务器在之后 10 分钟内拒绝该机器人登录，所以停用后最长约 10 分钟收不到消息。</li>
          <li>api_id 和 api_hash 加入后先向 Telegram 校验，校验不通过不会切换。</li>
        </ul>
      </section>
    </>
  )
}

function formatTime(value) {
  const date = new Date(String(value).replace(' ', 'T') + (String(value).endsWith('Z') ? '' : 'Z'))
  return Number.isNaN(date.getTime()) ? String(value) : date.toLocaleString('zh-CN', { hour12: false })
}
