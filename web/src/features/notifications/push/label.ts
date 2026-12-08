const MAX = 64

function browser(ua: string): string | null {
  if (/Edg\//.test(ua)) return 'Edge'
  if (/OPR\/|Opera/.test(ua)) return 'Opera'
  if (/Firefox\/|FxiOS/.test(ua)) return 'Firefox'
  if (/Chrome\/|CriOS/.test(ua)) return 'Chrome'
  if (/Safari\//.test(ua)) return 'Safari'
  return null
}

export function deviceLabel(ua: string, platform = ''): string {
  let label: string
  if (/iPhone|iPod/.test(ua)) {
    label = 'iPhone'
  } else if (/iPad/.test(ua)) {
    label = 'iPad'
  } else {
    const os = /Android/.test(ua) ? 'Android'
      : /Windows/.test(ua) || /^Win/.test(platform) ? 'Windows'
        : /Macintosh|Mac OS X/.test(ua) || /^Mac/.test(platform) ? 'Mac'
          : /CrOS/.test(ua) ? 'ChromeOS'
            : /Linux|X11/.test(ua) ? 'Linux'
              : null
    const b = browser(ua)
    label = os && b ? `${os} · ${b}` : os ?? b ?? 'Browser'
  }
  return label.slice(0, MAX)
}
