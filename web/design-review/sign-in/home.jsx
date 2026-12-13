import React, { useRef, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { ArrowLeft, Check, ChevronDown, ChevronRight, Plus, Search, SlidersHorizontal } from 'lucide-react'
import { Phone, seed, originalPlan, accounts, money, Sheet, Tile, txInfo } from '../review'
import logo from '../../src/assets/econumo.svg?inline'
import '../review.css'
import './home.css'
import './accounts.css'

const folders = [
  {name:'Personal', members:['Everyday','Savings']},
  {name:'Family', members:['Joint account']},
]

function changeFor(entry, account) {
  if (entry.to === account) return entry.amount
  if (entry.account !== account) return 0
  return entry.type === 'Income' ? entry.amount : -entry.amount
}

function Home() {
  const [ledger, setLedger] = useState(seed)
  const [plan, setPlan] = useState(originalPlan)
  const [budget, setBudget] = useState(false)
  const [account, setAccount] = useState(accounts[0].name)
  const [detail, setDetail] = useState(false)
  const [collapsed, setCollapsed] = useState({})
  const [query, setQuery] = useState('')
  const [type, setType] = useState('All')
  const [filters, setFilters] = useState(false)
  const [sheet, open] = useState(null)
  const panel = useRef()
  const balances = Object.fromEntries(accounts.map(a=>[a.name, ledger.reduce((v,t)=>v+changeFor(t,a.name),a.opening)]))
  const rows = ledger.filter(t=>(t.account===account || t.to===account) && (type==='All'||t.type===type) &&
    [t.name,t.category,t.account,t.to].filter(Boolean).join(' ').toLowerCase().includes(query.trim().toLowerCase()))
  const days = [...new Set(rows.map(t=>t.day))].sort((a,b)=>b-a)
  const save = entry=>setLedger(items=>[entry,...items])
  function select(name) {
    setAccount(name); setDetail(true); setQuery(''); setType('All'); setFilters(false)
    panel.current?.scrollTo?.(0,0)
  }
  return <main className="workspace accountWorkspace">
    <div className="mast"><img src={logo} alt="Econumo"/><nav aria-label="Workspace">
      <button aria-current={!budget?'page':undefined} onClick={()=>{setBudget(false);setDetail(false)}}>Accounts</button>
      <button aria-current={budget?'page':undefined} onClick={()=>setBudget(true)}>Budget</button>
    </nav><a href="./index.html">Sign out</a></div>
    {budget ? <Phone initial="Budget" home ledger={ledger} save={save} plan={plan} setPlan={setPlan}/> :
      <div className={'accountLayout'+(detail?' hasDetail':'')}>
        <aside className="directory"><h1>Accounts</h1>
          {folders.map(f=><div className="folder" key={f.name}>
            <button className="folderTitle" aria-expanded={!collapsed[f.name]} onClick={()=>setCollapsed({...collapsed,[f.name]:!collapsed[f.name]})}>
              <strong>{f.name}</strong><span>{money(f.members.reduce((v,n)=>v+balances[n],0))}</span><ChevronDown size={16}/>
            </button>
            {!collapsed[f.name] && f.members.map(n=><button className="accountItem" key={n} aria-pressed={account===n} onClick={()=>select(n)}>
              <Tile info={accounts.find(a=>a.name===n)}/><span><strong>{n}</strong><small>{money(balances[n])}</small></span><ChevronRight size={16}/>
            </button>)}
          </div>)}
        </aside>
        <article className="ledgerPanel" ref={panel}>
          <button className="backAccounts" onClick={()=>setDetail(false)}><ArrowLeft size={16}/> Accounts</button>
          <div className="ledgerTop"><div><h2>{account}</h2><div className="ledgerBalance">{money(balances[account])} <small>CAD</small></div></div>
            <button className="entryAction" onClick={()=>open({kind:'entry'})}><Plus size={17}/> Add transaction</button></div>
          <div className="ledgerTools"><label><Search size={18}/><input type="search" aria-label="Search transactions" placeholder="Search transactions" value={query} onChange={e=>setQuery(e.target.value)}/></label>
            <button aria-label="Filter transactions" aria-expanded={filters} onClick={()=>setFilters(!filters)}><SlidersHorizontal size={19}/>{type==='All'?'Filter':type}</button></div>
          {filters && <div className="typeOptions">{['All','Expense','Income','Transfer'].map(t=><button key={t} aria-pressed={type===t} onClick={()=>setType(t)}>{type===t&&<Check size={14}/>} {t}</button>)}</div>}
          {days.map(day=><div key={day} className="postingDay"><h3>{day===25?'Today':day===24?'Yesterday':new Date(2026,10,day).toLocaleDateString('en-CA',{weekday:'long'})} <span>Nov {day}</span></h3>
            {rows.filter(t=>t.day===day).map(t=>{const delta=changeFor(t,account);return <button className="posting" key={t.id} onClick={()=>open({kind:'detail',t})}>
              <Tile info={txInfo(t)}/><span><strong>{t.name}</strong><small>{t.type==='Transfer'?t.account+' → '+t.to:t.category}</small></span>
              <b className={delta>0?'credit':''}>{delta>0?'+':'−'}{money(Math.abs(delta))}</b></button>})}
          </div>)}
          {!days.length&&<p className="empty">{query||type!=='All'?'No matching transactions.':'No transactions yet.'}</p>}
          {sheet&&<Sheet sheet={sheet} open={open} phone={panel} save={save} account={account}/>}
        </article>
      </div>}
  </main>
}
createRoot(document.getElementById('home')).render(<Home/>)
