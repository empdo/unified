import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import '@fontsource-variable/saira/wdth.css'
import '@fontsource-variable/source-serif-4/index.css'
import SignInApp from './App'
import '../styles/tokens.css'
import '../styles/base.css'
import '../styles/shell.css'
import './signin.css'

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <SignInApp />
  </StrictMode>,
)
