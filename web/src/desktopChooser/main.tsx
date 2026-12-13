import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import './chooser.css'
import { ChooserApp } from './ChooserApp'

document.documentElement.lang = navigator.language
createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <ChooserApp />
  </StrictMode>,
)
