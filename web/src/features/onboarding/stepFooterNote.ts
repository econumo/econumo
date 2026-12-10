import { createContext, type ReactNode } from 'react'

// What the page shows right above a step's footer, below the step's own content.
export const StepFooterNote = createContext<ReactNode>(null)
