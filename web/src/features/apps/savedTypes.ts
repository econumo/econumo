export interface Observed {
  savedAt: number
  confirmedAt: number
}

export interface DeliveryCandidate {
  saved: { data: string; savedAt: string }
  observed: Observed
}

export interface CodeAttempt {
  // The attempt's absolute end: its start plus CODE_REQUEST_TIMEOUT_MS.
  deadline: number
  // authorityEpoch(appId) when the attempt started.
  epoch: number
  stillValid(): boolean
}
