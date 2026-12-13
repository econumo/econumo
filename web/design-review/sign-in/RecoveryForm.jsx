import React, { useState } from 'react'
import { ArrowRight, Eye, EyeOff } from 'lucide-react'
import { isValidEmail, isValidPassword, isValidRecoveryCode } from '../../src/lib/validation'

export default function RecoveryForm({ initialEmail, onComplete }) {
  const [email, setEmail] = useState(initialEmail)
  const [previewCode, setPreviewCode] = useState('')
  const [error, setError] = useState('')
  const [visible, setVisible] = useState(false)
  const [resent, setResent] = useState(false)

  function requestCode(event) {
    event.preventDefault()
    if (!isValidEmail(email.trim())) {
      setError('Enter a valid email address.')
      event.currentTarget.elements.email.focus()
      return
    }
    setEmail(email.trim())
    setError('')
    setPreviewCode('381624')
  }

  function finish(event) {
    event.preventDefault()
    const { code, password } = event.currentTarget.elements
    if (!isValidRecoveryCode(code.value) || code.value !== previewCode) {
      setError('Enter the latest six-digit code.')
      code.focus()
    } else if (!isValidPassword(password.value)) {
      setError('Use 8 to 128 characters for your new password.')
      password.focus()
    } else {
      onComplete(email)
    }
  }

  if (!previewCode) return <>
    <h1>Reset password.</h1>
    <p className="recovery-copy">Enter the email you use for Econumo to get a six-digit recovery code.</p>
    <form noValidate onSubmit={requestCode}>
      <label>Email<input name="email" autoFocus type="email" autoComplete="email" required value={email}
        placeholder="you@example.com" onChange={e=>{setEmail(e.target.value); setError('')}}/></label>
      {error && <span className="recovery-error" role="alert">{error}</span>}
      <button className="primary">Send recovery code<ArrowRight size={19}/></button>
    </form>
  </>

  return <>
    <h1>Check your email.</h1>
    <p className="recovery-copy">Use the code for <strong>{email}</strong>. <button className="text-action" onClick={()=>{
      setPreviewCode(''); setError(''); setVisible(false); setResent(false)
    }}>Change email</button></p>
    <form key="verify" noValidate onSubmit={finish} onChange={()=>setError('')}>
      <label>Recovery code<input key={previewCode} name="code" className="recovery-code" autoFocus type="text"
        inputMode="numeric" autoComplete="one-time-code" maxLength={6} placeholder="000000" required/></label>
      <div className="preview-code"><span role="status">{resent ? 'New preview code' : 'Preview code'} <strong>{previewCode}</strong></span>
        <button type="button" className="text-action" onClick={()=>{
          setPreviewCode(String((Number(previewCode) + 173219) % 1000000).padStart(6,'0')); setResent(true); setError('')
        }}>Resend code</button></div>
      <label htmlFor="new-password">New password</label>
      <div className="password recovery-password"><input id="new-password" name="password" type={visible?'text':'password'}
        autoComplete="new-password" placeholder="8 to 128 characters" required/>
        <button type="button" aria-label={visible?'Hide password':'Show password'} aria-pressed={visible} onClick={()=>setVisible(!visible)}>
          {visible?<EyeOff size={19}/>:<Eye size={19}/>}
        </button></div>
      <p className="recovery-warning">Resetting your password signs out all sessions, revokes API tokens, and removes linked sign-in methods that use a different email address.</p>
      {error && <span className="recovery-error" role="alert">{error}</span>}
      <button className="primary">Reset password<ArrowRight size={19}/></button>
    </form>
  </>
}
