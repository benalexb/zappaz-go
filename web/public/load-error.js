// Shows the message of index.html when the app cannot start. A file of its own, because the CSP blocks inline scripts and
// the app's modules may be what failed. The app removes the message when it renders.
addEventListener('error', () => document.getElementById('load-error')?.removeAttribute('hidden'), true)
