import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import './index.css'
import './data/data.css' // .panel, .panel-h and the bar list are shared by every screen, not only the ones that import Panel
import { applyTheme } from './shell/theme'
import { startRouter } from './shell/router'
import { Boundary } from './ui/boundary'
import { TooltipProvider } from './ui/tooltip'
import { App } from './App'

// Before the first paint: the theme (dark unless the viewer chose light) and any legacy-link redirect.
applyTheme()
startRouter()

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <TooltipProvider>
      <Boundary root frame={(m) => <main className="center-screen">{m}</main>}>
        <App />
      </Boundary>
    </TooltipProvider>
  </StrictMode>,
)
