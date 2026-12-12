// redirect leaves the app for an external page, such as Google's sign-in.
export function redirect(url: string) {
  window.location.assign(url)
}
