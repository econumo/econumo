import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import './chooser.css'
import { ChooserApp } from './ChooserApp'
import { followColorScheme } from './colorScheme'

document.documentElement.lang = navigator.language
followColorScheme(document.documentElement, window.matchMedia('(prefers-color-scheme: dark)'))
createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <ChooserApp />
  </StrictMode>,
)
