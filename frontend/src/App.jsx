import { useEffect, useState } from 'react'
import { defaultAppearance, quizApi } from './api.js'
import Quiz from './pages/Quiz/index.jsx'
import Admin from './pages/Admin/index.jsx'

export default function App() {
  const [appearance, setAppearance] = useState(defaultAppearance)

  useEffect(() => {
    quizApi.appearance()
      .then((data) => setAppearance(normalizeAppearance(data)))
      .catch(() => setAppearance(defaultAppearance))
  }, [])

  useEffect(() => {
    setUploadedFontFace(appearance.site_font_url)
    document.documentElement.style.setProperty('--app-font-family', appearance.site_font_family || defaultAppearance.site_font_family)
    document.title = appearance.site_name || defaultAppearance.site_name
  }, [appearance])

  // Telegram WebApp lifecycle & theme integration
  useEffect(() => {
    const wa = window.Telegram?.WebApp
    if (!wa) return

    // Apply Telegram theme
    const applyTelegramTheme = () => {
      const tp = wa.themeParams
      const root = document.documentElement
      if (tp.bg_color) root.style.setProperty('--tg-theme-bg-color', tp.bg_color)
      if (tp.text_color) root.style.setProperty('--tg-theme-text-color', tp.text_color)
      if (tp.hint_color) root.style.setProperty('--tg-theme-hint-color', tp.hint_color)
      if (tp.button_color) root.style.setProperty('--tg-theme-button-color', tp.button_color)
      if (tp.button_text_color) root.style.setProperty('--tg-theme-button-text-color', tp.button_text_color)
      if (tp.secondary_bg_color) root.style.setProperty('--tg-theme-secondary-bg-color', tp.secondary_bg_color)

      // Set header color to match
      try {
        wa.setHeaderColor(tp.bg_color || '#f7f5ee')
        wa.setBackgroundColor(tp.bg_color || '#f7f5ee')
      } catch (e) { /* not supported in older versions */ }
    }

    applyTelegramTheme()
    wa.onEvent('themeChanged', applyTelegramTheme)

    // Configure back button for admin pages
    if (window.location.pathname.startsWith('/admin')) {
      try {
        const BackButton = wa.BackButton
        BackButton.onClick(() => window.history.back())
      } catch (e) { /* not supported */ }
    }

    // Listen for viewport changes
    wa.onEvent('viewportChanged', (e) => {
      const root = document.documentElement
      if (e.height) root.style.setProperty('--tg-viewport-height', e.height + 'px')
      if (e.isStateStable) {
        root.style.setProperty('--tg-viewport-stable-height', e.height + 'px')
      }
    })
  }, [])

  const path = window.location.pathname
  if (path.startsWith('/admin')) {
    return <Admin appearance={appearance} onAppearanceChange={(next) => setAppearance(normalizeAppearance(next))} />
  }
  return <Quiz appearance={appearance} />
}

function normalizeAppearance(data = {}) {
  return {
    site_name: data.site_name || defaultAppearance.site_name,
    site_logo_url: data.site_logo_url || '',
    site_font_family: data.site_font_family || defaultAppearance.site_font_family,
    site_font_url: data.site_font_url || ''
  }
}

function setUploadedFontFace(fontUrl) {
  const id = 'uploaded-site-font-face'
  const existing = document.getElementById(id)
  if (!fontUrl) {
    existing?.remove()
    return
  }

  const style = existing || document.createElement('style')
  style.id = id
  style.textContent = `
@font-face {
  font-family: "UploadedSiteFont";
  src: url(${JSON.stringify(fontUrl)});
  font-weight: 100 900;
  font-style: normal;
  font-display: swap;
}
`
  if (!existing) document.head.appendChild(style)
}
