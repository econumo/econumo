import { createContext } from 'react'

/**
 * Whether the list around a launcher comes from an answer of this session (`isUsableNow`): only
 * then may it show a dot or a call to action, as a cached list may predate an approval. Given by
 * the list and not asked by each launcher, which mounts after the answer that made it appear and
 * would wait for the next one.
 */
export const AppsLiveContext = createContext(false)
