import { mount } from 'svelte'
// Fonts are bundled into the binary: the desktop app and offline servers never fetch from the internet.
import '@fontsource/ibm-plex-sans/400.css'
import '@fontsource/ibm-plex-sans/500.css'
import '@fontsource/ibm-plex-sans/600.css'
import '@fontsource/ibm-plex-mono/400.css'
import '@fontsource/ibm-plex-mono/600.css' // bold in the terminal
import './app.css'
import App from './App.svelte'

export default mount(App, { target: document.getElementById('app')! })
