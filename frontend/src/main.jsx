import React, { Component } from 'react'
import { createRoot } from 'react-dom/client'
import App from './App.jsx'
import './styles/index.css'

class AppErrorBoundary extends Component {
  state = { error: null }

  static getDerivedStateFromError(error) {
    return { error }
  }

  componentDidCatch(error, info) {
    console.error('nmVerify render error', error, info)
  }

  render() {
    if (!this.state.error) return this.props.children
    return (
      <main className="verify-shell app-error-shell">
        <section className="panel app-error-panel">
          <h1>页面加载失败</h1>
          <p>前端发生了运行错误，刷新后仍然出现时请保留下面的错误信息。</p>
          <code>{this.state.error.message || String(this.state.error)}</code>
          <button className="primary-button" type="button" onClick={() => window.location.reload()}>
            重新加载
          </button>
        </section>
      </main>
    )
  }
}

createRoot(document.getElementById('root')).render(
  <React.StrictMode>
    <AppErrorBoundary>
      <App />
    </AppErrorBoundary>
  </React.StrictMode>
)
