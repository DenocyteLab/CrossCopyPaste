// Runs before the app (see index.html): the theme picked in this browser, or
// else the device's (core/theme.ts follows it from then on).
{
  let picked = null;
  try {
    picked = localStorage.getItem('ccopy-theme-picked');
  } catch {
    // Storage blocked: the device's.
  }
  if (picked !== 'light' && picked !== 'dark') {
    picked = matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark';
  }
  if (picked === 'light') {
    document.documentElement.dataset.theme = 'light';
    document.querySelector('meta[name="theme-color"]')?.setAttribute('content', '#FFFBF3');
  }
}
