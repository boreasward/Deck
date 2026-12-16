import { createRoot } from 'react-dom/client'
import { App } from './App'
import { desktop } from './desktop'

createRoot(document.getElementById('root')!).render(<App client={desktop} />)
