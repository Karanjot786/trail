import type { Theme } from 'vitepress'
import { inBrowser } from 'vitepress'
import DefaultTheme from 'vitepress/theme-without-fonts'
import '@fontsource-variable/geist'
import '@fontsource-variable/geist-mono'
import '../../../src/styles/tokens.css'
import '../../../src/styles/chrome.css'
import './styles/vars.css'
import './styles/base.css'
import './styles/doc.css'
import './styles/code.css'
import './styles/motion.css'
import Layout from './Layout.vue'
import { installPageEnter } from './motion'
import { isDocsPath } from '../site'

export default {
  extends: DefaultTheme,
  Layout,
  enhanceApp({ router }) {
    if (!inBrowser) return
    // The VitePress router takes every same-origin HTML link, including the
    // landing page and the demo. Send anything outside /docs/ to the browser.
    // Never the page already on screen: the host serves this app as the 404 page
    // for any unknown URL, and loading that URL again would loop forever.
    const prev = router.onBeforeRouteChange
    router.onBeforeRouteChange = (to) => {
      // `to` is a path. Appending it to the origin keeps "//host" a path.
      const { pathname } = new URL(location.origin + to)
      if (!isDocsPath(pathname) && pathname !== location.pathname) {
        location.assign(to)
        return false
      }
      return prev?.(to)
    }
    installPageEnter(router)
    // Code copy buttons: VitePress shows the check for 2s; bring it back after 1.5s.
    addEventListener('click', (e) => {
      const btn = (e.target as Element).closest?.('.vp-doc button.copy')
      if (btn) setTimeout(() => btn.classList.remove('copied'), 1500)
    })
  },
} satisfies Theme
