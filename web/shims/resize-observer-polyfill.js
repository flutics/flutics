// ponytail: Flutics targets browsers with native ResizeObserver; avoid the
// resize-observer-polyfill global detection that uses Function('return this')()
// (CSP blocks it as eval). Upgrade path: ship a no-eval polyfill if we must support legacy browsers.
const RO = globalThis.ResizeObserver;
if (!RO) {
  throw new Error('ResizeObserver is not available in this browser');
}
export default RO;