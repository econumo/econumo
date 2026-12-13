import React, { useState } from 'react'
import { createRoot } from 'react-dom/client'
import { Eye, EyeOff, ArrowRight, ChevronDown, X, Server } from 'lucide-react'
import logo from '../../src/assets/econumo-dark.svg?inline'
import { isValidEmail, isValidName, isValidPassword } from '../../src/lib/validation'
import RecoveryForm from './RecoveryForm'
import './style.css'

function SignIn() {
  const [mode, setMode] = useState(({ '#register': 'join', '#recover': 'reset' }[location.hash] ?? 'sign'))
  const [visible, setVisible] = useState(false)
  const [server, setServer] = useState('https://app.econumo.com')
  const [editing, setEditing] = useState(false)
  const [notice, setNotice] = useState('')
  const [rememberedEmail, setRememberedEmail] = useState('')
  const reset = mode === 'reset'
  const title = {sign:'Welcome back.', reset:'Reset password.', join:'Create an account.'}[mode]
  function change(next) { setMode(next); setNotice(''); setVisible(false) }
  return <main>
    <header><img src={logo} alt="Econumo"/><div className="coins" aria-hidden="true">
      <i className="coin far"/><i className="coin middle"/><i className="coin near"/>
    </div></header>
    <section aria-label="Account access">
      <button className="server" onClick={()=>setEditing(true)}><Server size={15}/>{server==='https://app.econumo.com'?'Econumo Cloud':new URL(server).host}<ChevronDown size={14}/></button>
      {!reset && <h1>{title}</h1>}
      {reset ? <RecoveryForm key={server} initialEmail={rememberedEmail} onComplete={email => {
        setRememberedEmail(email)
        change('sign')
        setNotice('Password reset complete in this preview. Sign in with your new password.')
      }}/> : mode === 'join' ? <RegistrationForm onComplete={email => {
        setRememberedEmail(email)
        change('sign')
        setNotice('Preview complete. Your email is ready for sign-in.')
      }}/> : <form key={mode} onSubmit={e=>{e.preventDefault();window.location.assign('./home.html')}}>
        <label>Email<input value={rememberedEmail} onChange={e=>setRememberedEmail(e.target.value)} type="email" autoComplete="email" placeholder="you@example.com" required/></label>
        {!reset && <label>Password<span className="password"><input type={visible?'text':'password'} autoComplete="current-password" required/><button type="button" aria-label={visible?'Hide password':'Show password'} onClick={()=>setVisible(!visible)}>{visible?<EyeOff size={19}/>:<Eye size={19}/>}</button></span></label>}
        {mode==='sign'&&<button type="button" className="forgot" onClick={()=>change('reset')}>Forgot password?</button>}
        <button className="primary">Sign in<ArrowRight size={19}/></button>
      </form>}
      {(mode==='sign' || (mode==='join' && new URL(server).origin==='https://app.econumo.com'))&&<><div className="divider">or continue with</div><div className="providers">{['Apple','Google'].map(p=><button key={p} onClick={()=>setNotice('Design preview · Continue with '+p+' selected.')}><b aria-hidden="true">{p==='Apple'?'':'G'}</b>{p}</button>)}</div></>}
      {mode === 'join' && <p className="registration-terms">By registering, you agree to our <a href="https://econumo.com/docs/legal/privacy-policy/" target="_blank" rel="noreferrer">Privacy Policy</a> and <a href="https://econumo.com/docs/legal/terms-of-service/" target="_blank" rel="noreferrer">Terms of Service</a>.</p>}
      <p role="status">{notice}</p>
      <footer>{mode==='sign'?<>New to Econumo? <button onClick={()=>change('join')}>Create an account</button></>:<button onClick={()=>change('sign')}>Back to sign in</button>}</footer>
    </section>
    {editing&&<ServerDialog server={server} close={()=>setEditing(false)} save={s=>{setServer(s);setEditing(false);setNotice('')}}/>}
  </main>
}

const registrationFields = [
  { name: 'name', label: 'Name', placeholder: 'Your name', autoComplete: 'name' },
  { name: 'email', label: 'Email', placeholder: 'Your email', autoComplete: 'email' },
  { name: 'password', label: 'Password', placeholder: 'Password', autoComplete: 'new-password' },
  { name: 'confirm', label: 'Confirm password', placeholder: 'Re-enter password', autoComplete: 'new-password' },
]

function registrationErrors(values) {
  return {
    name: !values.name ? 'Required field' : !isValidName(values.name) && 'Enter a name between 2 and 64 characters',
    email: !values.email ? 'Required field' : !isValidEmail(values.email) && 'Enter a valid email',
    password: !values.password ? 'Required field' : !isValidPassword(values.password) && 'Use 8 to 128 characters',
    confirm: !values.confirm ? 'Re-enter password' : values.confirm !== values.password && 'Passwords do not match',
  }
}

function RegistrationForm({ onComplete }) {
  const [values, setValues] = useState({ name: '', email: '', password: '', confirm: '' })
  const [touched, setTouched] = useState({})
  const [revealed, setRevealed] = useState({})
  const errors = registrationErrors(values)
  function submit(event) {
    event.preventDefault()
    const invalid = registrationFields.find(field => errors[field.name])
    if (invalid) {
      setTouched({ name: true, email: true, password: true, confirm: true })
      event.currentTarget.elements.namedItem(invalid.name).focus()
      return
    }
    onComplete(values.email)
  }
  return <form noValidate onSubmit={submit}>
    {registrationFields.map(({ name, label, placeholder, autoComplete }) => {
      const secret = autoComplete === 'new-password'
      const error = touched[name] && errors[name]
      const id = 'register-' + name
      return <div className="registration-field" key={name}>
        <label htmlFor={id}>{label}</label>
        <div className={secret ? 'password' : undefined}>
          <input id={id} name={name} type={secret && !revealed[name] ? 'password' : name === 'email' ? 'email' : 'text'}
            value={values[name]} required placeholder={placeholder} autoComplete={autoComplete}
            onChange={event => setValues({ ...values, [name]: event.target.value })}
            onBlur={() => setTouched({ ...touched, [name]: true })}
            aria-invalid={Boolean(error)} aria-describedby={error ? id + '-error' : undefined}/>
          {secret && <button type="button" aria-label={(revealed[name] ? 'Hide ' : 'Show ') + label.toLowerCase()}
            aria-pressed={Boolean(revealed[name])} onClick={() => setRevealed({ ...revealed, [name]: !revealed[name] })}>
            {revealed[name] ? <EyeOff size={19}/> : <Eye size={19}/>}
          </button>}
        </div>
        {error && <span id={id + '-error'} role="alert">{error}</span>}
      </div>
    })}
    <button className="primary">Sign up<ArrowRight size={19}/></button>
  </form>
}

function ServerDialog({server,close,save}) {
  return <dialog ref={el=>{if(el&&!el.open)el.showModal()}} onCancel={close}>
    <div className="sheethead"><h2>Connect to a server</h2><button aria-label="Close" onClick={close}><X size={20}/></button></div>
    <form onSubmit={e=>{e.preventDefault();save(new URL(e.currentTarget.elements.address.value).href.replace(/\/$/,''))}}>
      <label>Server address<input name="address" type="url" pattern="https?://.+" defaultValue={server} required autoFocus/></label>
      <button className="primary">Use this server<ArrowRight size={18}/></button>
      <button type="button" onClick={()=>save('https://app.econumo.com')}>Use Econumo Cloud</button>
    </form>
  </dialog>
}
createRoot(document.getElementById('root')).render(<SignIn/>)
