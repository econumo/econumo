// The icon catalogue (Material Symbols ligature names) shared with the Go
// server lives in icons/icons.json. Check a new name renders in the bundled
// Material Symbols Rounded font before adding it (a missing ligature falls
// back to raw text).
import list from '../../../icons/icons.json'

export const icons: string[] = list

const unique = Array.from(new Set(icons))

// The Vue app capped the picker at 45 icons to keep its paginator small; the
// carousel picker shows the whole catalogue.
export const availableIcons = unique

// The empty ring a new category, envelope or account shows until the user or
// an icon suggestion picks a real icon: it must not read as a wrong guess.
// Mirrors icons.Placeholder on the server.
export const placeholderIcon = 'radio_button_unchecked'

export const defaultAccountIcon = placeholderIcon

export const defaultCategoryIcon = placeholderIcon

export const defaultEnvelopeIcon = placeholderIcon

// The icon picker page to open on: the one holding the current icon. The placeholder is the
// catalogue's last entry, so a new item opens on the first page instead.
export function startPageOf(pages: readonly (readonly string[])[], value: string): number {
  if (value === placeholderIcon) {
    return 0
  }
  return Math.max(
    0,
    pages.findIndex((page) => page.includes(value)),
  )
}
