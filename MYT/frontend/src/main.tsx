// 渲染入口：挂载 App 到 DOM。

import React from 'react'
import ReactDOM from 'react-dom/client'
import App from './App'
import './style.css'
import './i18n'

ReactDOM.createRoot(document.getElementById('root') as HTMLElement).render(
  <React.StrictMode>
    <App />
  </React.StrictMode>,
)
