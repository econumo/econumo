import React, { useState, useRef, useEffect } from "react";
import { createRoot } from "react-dom/client";
import {
  Wallet,
  Layers,
  List,
  Plus,
  ArrowUpRight,
  ChevronRight,
  ShoppingBasket,
  Coffee,
  TrainFront,
  Home,
  PiggyBank,
  CreditCard,
  X,
  SlidersHorizontal,
  Briefcase,
  ArrowLeftRight,
  UsersRound,
  Check,
} from "lucide-react";

const accounts = [
  { name: "Everyday", opening: 249880, icon: Wallet, style: "gold" },
  { name: "Joint account", opening: 603200, icon: CreditCard, style: "blue" },
  { name: "Savings", opening: 480000, icon: PiggyBank, style: "pink" },
];
const groups = {
  Groceries: { icon: ShoppingBasket, style: "green", color: "#779775" },
  Dining: { icon: Coffee, style: "pink", color: "#cf8875" },
  Transport: { icon: TrainFront, style: "blue", color: "#829cb5" },
  Housing: { icon: Home, style: "gold", color: "#d6a346" },
};
const originalPlan = {
  Groceries: 60000,
  Dining: 24000,
  Transport: 18000,
  Housing: 120000,
};
const seed = [
  ["Farmers market", 3250, "Groceries", "Everyday", 25],
  ["Matchstick Coffee", 850, "Dining", "Everyday", 25],
  ["Compass Card", 4000, "Transport", "Everyday", 24],
  ["Payroll", 245000, "Income", "Everyday", 23],
  ["Save-On-Foods", 8732, "Groceries", "Joint account", 22],
  ["Tacofino", 4850, "Dining", "Joint account", 20],
  ["November rent", 120000, "Housing", "Joint account", 1],
].map(([name, amount, category, account, day], id) => ({
  id,
  name,
  amount,
  category,
  account,
  day,
  type: category === "Income" ? "Income" : "Expense",
}));
const money = (cents) =>
  (cents / 100).toLocaleString("en-CA", { style: "currency", currency: "CAD" });
const tabs = { Budget: Layers, Accounts: Wallet, Activity: List };
const refs = [
  "Getting started",
  "Create account",
  "Account activity",
  "Add transaction",
  "Household budget",
];
const txInfo = (t) =>
  groups[t.category] || {
    icon: t.type === "Transfer" ? ArrowLeftRight : Briefcase,
    style: "green",
  };
const sum = (values) => values.reduce((a, b) => a + b, 0);
function Tile({ info }) {
  const Icon = info.icon;
  return (
    <span className={"tile " + info.style}>
      <Icon size={19} />
    </span>
  );
}
function Section({ title, side }) {
  return (
    <div className="section">
      <h3>{title}</h3>
      {side}
    </div>
  );
}
function BudgetDial({ used, total }) {
  const fraction = Math.min(1, used / total);
  return (
    <section className="dialPanel" aria-label="Monthly budget">
      <div className="dialHeader">
        <span>Household budget</span>
        <span>CAD</span>
      </div>
      <div className="dial">
        <svg viewBox="0 0 300 164" aria-hidden="true">
          {Array.from({ length: 48 }, (_, i) => {
            const angle = Math.PI * (1 - i / 47);
            const radius = i % 4 === 0 ? 111 : 118;
            return (
              <line
                key={i}
                x1={150 + 130 * Math.cos(angle)}
                y1={148 - 130 * Math.sin(angle)}
                x2={150 + radius * Math.cos(angle)}
                y2={148 - radius * Math.sin(angle)}
                stroke={i + 0.5 <= fraction * 48 ? "#ffd044" : "#796d98"}
                strokeWidth="4"
                strokeLinecap="round"
              />
            );
          })}
        </svg>
        <div className="dialReadout">
          <span>{used > total ? "Over budget" : "Left to spend"}</span>
          <strong>{money(Math.abs(total - used))}</strong>
        </div>
      </div>
      <div className="dialFooter">
        <div>
          <span>Spent</span>
          <b>{money(used)}</b>
        </div>
        <div>
          <span>Planned</span>
          <b>{money(total)}</b>
        </div>
      </div>
    </section>
  );
}
function BalanceTrend({ ledger, balance }) {
  const closing = Array.from(
    { length: 25 },
    (_, i) =>
      balance -
      sum(
        ledger
          .filter((t) => t.day > i + 1)
          .map((t) =>
            t.type === "Transfer"
              ? 0
              : t.type === "Income"
                ? t.amount
                : -t.amount,
          ),
      ),
  );
  const min = Math.min(...closing),
    range = Math.max(...closing) - min || 1;
  const points = closing.map((v, i) => [i * 12, 50 - ((v - min) / range) * 40]);
  const path = points
    .map(([x, y], i) => (i === 0 ? "M0 " + y : "H" + x + " V" + y))
    .join(" ");
  return (
    <section className="balancePanel">
      <span>Total balance · CAD</span>
      <strong>{money(balance)}</strong>
      <svg
        viewBox="0 0 288 56"
        role="img"
        aria-label={
          "Daily closing balance, November 1 to 25. Low " +
          money(min) +
          ", high " +
          money(Math.max(...closing))
        }
      >
        <path d={path + " V56 H0 Z"} fill="currentColor" opacity=".1" />
        <path
          d={path}
          fill="none"
          stroke="currentColor"
          strokeWidth="2.5"
          strokeLinejoin="round"
        />
      </svg>
      <div>
        <span>Nov 1</span>
        <span>Nov 25</span>
      </div>
    </section>
  );
}
function Rows({ items, open }) {
  return items.map((t) => (
    <button
      className="row"
      key={t.id}
      onClick={() => open({ kind: "detail", t })}
    >
      <Tile info={txInfo(t)} />
      <span className="grow">
        <strong>{t.name}</strong>
        <small>
          {t.category} · {t.account}
        </small>
      </span>
      <b className={t.type === "Income" ? "positive" : ""}>
        {t.type === "Income" ? "+" : t.type === "Expense" ? "−" : ""}
        {money(t.amount)}
      </b>
    </button>
  ));
}

export function Phone({ initial, ledger, save, plan, setPlan, home = false }) {
  const [page, setPage] = useState(initial),
    [sheet, open] = useState(null),
    [query, setQuery] = useState(""),
    [filter, setFilter] = useState("All"),
    [account, setAccount] = useState("All");
  const phone = useRef(),
    scroll = useRef();
  const go = (p) => {
    setPage(p);
    setQuery("");
    setFilter("All");
    setAccount("All");
    scroll.current?.scrollTo(0, 0);
  };
  const balances = accounts.map(
    (a) =>
      a.opening +
      sum(
        ledger.map(
          (t) =>
            (t.account === a.name
              ? (t.type === "Income" ? 1 : -1) * t.amount
              : 0) + (t.to === a.name ? t.amount : 0),
        ),
      ),
  );
  const spent = Object.fromEntries(
    Object.keys(groups).map((c) => [
      c,
      sum(
        ledger
          .filter((t) => t.category === c && t.type === "Expense")
          .map((t) => t.amount),
      ),
    ]),
  );
  const total = sum(Object.values(plan)),
    used = sum(Object.values(spent));
  const visible = ledger.filter(
    (t) =>
      [t.name, t.category, t.account, t.to]
        .filter(Boolean)
        .join(" ")
        .toLowerCase()
        .includes(query.trim().toLowerCase()) &&
      (filter === "All" || t.type === filter) &&
      (account === "All" || [t.account, t.to].includes(account)),
  );
  const days = [...new Set(visible.map((t) => t.day))].sort((a, b) => b - a);
  return (
    <article className="phone" ref={phone} aria-label={initial + " preview"}>
      <div className={"scroll view-" + page.toLowerCase()} ref={scroll}>
        <header className="phoneHead">
          <span className="household">
            <UsersRound size={15} /> Household
          </span>
          <span>November 2026</span>
        </header>
        <h2>{page === "Activity" && account !== "All" ? account : page}</h2>
        {page === "Activity" && account !== "All" && (
          <div className="accountBalance">
            {money(balances[accounts.findIndex((a) => a.name === account)])}
          </div>
        )}
        {page === "Accounts" && (
          <>
            <BalanceTrend ledger={ledger} balance={sum(balances)} />
            <Section title="Your accounts" />
            <div className="rows">
              {accounts.map((a, i) => (
                <button
                  className="row"
                  key={a.name}
                  onClick={() => {
                    go("Activity");
                    setAccount(a.name);
                  }}
                >
                  <Tile info={a} />
                  <strong className="grow">{a.name}</strong>
                  <b>{money(balances[i])}</b>
                  <ChevronRight size={14} />
                </button>
              ))}
            </div>
            <Section
              title="Recent activity"
              side={
                <button className="link" onClick={() => go("Activity")}>
                  See all <ArrowUpRight size={13} />
                </button>
              }
            />
            <Rows items={ledger.slice(0, 2)} open={open} />
          </>
        )}
        {page === "Budget" && (
          <>
            <BudgetDial used={used} total={total} />
            <div className="categoryList"><Section
              title="Categories"
              side={<span className="hint">Available</span>}
            />
            {Object.entries(groups).map(([c, g]) => (
              <button
                className="budgetRow"
                key={c}
                onClick={() => open({ kind: "plan", category: c })}
              >
                <Tile info={g} />
                <span className="grow">
                  <span className="paired">
                    <strong>{c}</strong>
                    <b>{money(plan[c] - spent[c])}</b>
                  </span>
                  <small className="allocation">
                    {money(spent[c])} of {money(plan[c])} spent
                  </small>
                  <span className="thinMeter">
                    <i
                      style={{
                        background: g.color,
                        width: Math.min(100, (spent[c] / plan[c]) * 100) + "%",
                      }}
                    />
                  </span>
                </span>
                <ChevronRight size={14} />
              </button>
            ))}</div>
            {home && <div className="homeRecent">
              <Section title="Recent activity" side={<button className="link" onClick={() => go("Activity")}>See all <ArrowUpRight size={14}/></button>}/>
              <Rows items={ledger.slice(0, 3)} open={open}/>
            </div>}
          </>
        )}
        {page === "Activity" && (
          <>
            <div className="tools">
              <input
                type="search"
                aria-label="Search transactions"
                placeholder="Search transactions"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
              />
              <div className="filters">
                {["All", "Expense", "Income", "Transfer"].map((f) => (
                  <button
                    key={f}
                    aria-pressed={filter === f}
                    onClick={() => setFilter(f)}
                  >
                    {f === "All" ? f : f + "s"}
                  </button>
                ))}
              </div>
            </div>
            <button
              className="accountFilter"
              onClick={() => open({ kind: "filter" })}
            >
              <SlidersHorizontal size={14} />
              {account === "All" ? "All accounts" : account}
            </button>
            {days.map((day) => (
              <React.Fragment key={day}>
                <div className="day">
                  {day === 25
                    ? "Today"
                    : day === 24
                      ? "Yesterday"
                      : new Date(2026, 10, day).toLocaleDateString("en-CA", {
                          weekday: "long",
                        })}
                  <span>Nov {day}</span>
                </div>
                <Rows
                  items={visible.filter((t) => t.day === day)}
                  open={open}
                />
              </React.Fragment>
            ))}
            {!days.length && (
              <p className="empty">No matching transactions this month.</p>
            )}
          </>
        )}
      </div>
      <div className="dock">
        <nav aria-label="Main navigation">
          {Object.entries(tabs).map(([p, Icon]) => (
            <button
              key={p}
              aria-current={page === p ? "page" : undefined}
              onClick={() => go(p)}
            >
              <Icon size={18} />
              {p}
            </button>
          ))}
        </nav>
        <button
          className="add"
          aria-label="Add expense"
          onClick={() => open({ kind: "entry" })}
        >
          <Plus size={17} /> Add expense
        </button>
      </div>
      {sheet && (
        <Sheet
          key={sheet.kind}
          {...{
            sheet,
            open,
            phone,
            save,
            plan,
            setPlan,
            spent,
            account,
            setAccount,
          }}
        />
      )}
    </article>
  );
}

function Sheet({
  sheet,
  open,
  phone,
  save,
  plan,
  setPlan,
  spent,
  account,
  setAccount,
}) {
  const dialog = useRef(),
    [type, setType] = useState("Expense"),
    [from, setFrom] = useState(account === "All" ? "Everyday" : account);
  const close = () => open(null);
  useEffect(() => {
    const d = dialog.current,
      place = () => {
        const r = phone.current.getBoundingClientRect();
        d.style.setProperty("--left", r.left + "px");
        d.style.setProperty("--width", r.width + "px");
        d.style.setProperty(
          "--bottom",
          Math.max(0, innerHeight - r.bottom) + "px",
        );
      };
    place();
    d.showModal();
    window.addEventListener("resize", place);
    window.addEventListener("scroll", place);
    return () => {
      window.removeEventListener("resize", place);
      window.removeEventListener("scroll", place);
      d.close();
    };
  }, []);
  const submit = (e) => {
    e.preventDefault();
    const v = new FormData(e.currentTarget),
      amount = Math.round(Number(v.get("amount")) * 100);
    if (sheet.kind === "plan") {
      setPlan({ ...plan, [sheet.category]: amount });
    } else {
      const to = type === "Transfer" ? v.get("to") : undefined;
      const category = type === "Expense" ? v.get("category") : type;
      save({
        id: Date.now(),
        day: 25,
        type,
        account: from,
        to,
        amount,
        category,
        name:
          String(v.get("name") || "").trim() || (to ? "To " + to : category),
      });
    }
    close();
  };
  const t = sheet.t;
  const title = {
    entry: "New transaction",
    filter: "Choose account",
    plan: sheet.category,
    detail: "Transaction details",
  }[sheet.kind];
  return (
    <dialog
      ref={dialog}
      aria-label={title}
      onCancel={close}
      onClick={(e) => {
        if (
          e.target === dialog.current &&
          e.clientY < dialog.current.getBoundingClientRect().top
        )
          close();
      }}
    >
      <div className="handle" />
      <div className="sheetHead">
        <h3>{title}</h3>
        <button className="round" aria-label="Close" onClick={close}>
          <X size={18} />
        </button>
      </div>
      {sheet.kind === "filter" &&
        ["All", ...accounts.map((a) => a.name)].map((a) => (
          <button
            className="row"
            key={a}
            onClick={() => {
              setAccount(a);
              close();
            }}
          >
            <strong className="grow">{a === "All" ? "All accounts" : a}</strong>
            {account === a && <Check size={18} />}
          </button>
        ))}
      {sheet.kind === "detail" && (
        <>
          <div className="detail">
            <Tile info={txInfo(t)} />
            <h3>{t.name}</h3>
            <div className="big">{money(t.amount)}</div>
          </div>
          {Object.entries({
            Type: t.type,
            Account: t.account,
            ...(t.to ? { Destination: t.to } : {}),
            Category: t.category,
            Date: "November " + t.day + ", 2026",
          }).map(([k, v]) => (
            <p className="paired" key={k}>
              <span>{k}</span>
              <b>{v}</b>
            </p>
          ))}
        </>
      )}
      {["entry", "plan"].includes(sheet.kind) && (
        <form onSubmit={submit}>
          {sheet.kind === "entry" && (
            <div className="filters">
              {["Expense", "Income", "Transfer"].map((s) => (
                <button
                  type="button"
                  key={s}
                  aria-pressed={s === type}
                  onClick={() => setType(s)}
                >
                  {s}
                </button>
              ))}
            </div>
          )}
          <label>
            {sheet.kind === "plan" ? "Monthly allocation" : "Amount"} · CAD
            <input
              name="amount"
              type="number"
              step=".01"
              min=".01"
              max="99999999"
              inputMode="decimal"
              defaultValue={
                sheet.kind === "plan" ? plan[sheet.category] / 100 : ""
              }
              placeholder="0.00"
              required
            />
          </label>
          {sheet.kind === "plan" ? (
            <p>
              Spent this month <b>{money(spent[sheet.category])}</b>
            </p>
          ) : (
            <>
              <label>
                Account
                <select value={from} onChange={(e) => setFrom(e.target.value)}>
                  {accounts.map((a) => (
                    <option key={a.name}>{a.name}</option>
                  ))}
                </select>
              </label>
              {type === "Expense" && (
                <label>
                  Category
                  <select name="category">
                    {Object.keys(groups).map((c) => (
                      <option key={c}>{c}</option>
                    ))}
                  </select>
                </label>
              )}
              {type === "Transfer" && (
                <label>
                  Destination
                  <select name="to">
                    {accounts
                      .filter((a) => a.name !== from)
                      .map((a) => (
                        <option key={a.name}>{a.name}</option>
                      ))}
                  </select>
                </label>
              )}
              <label>
                Notes
                <input name="name" placeholder="Optional" />
              </label>
            </>
          )}
          <button className="save" type="submit">
            {sheet.kind === "plan" ? "Save allocation" : "Save transaction"}
          </button>
        </form>
      )}
    </dialog>
  );
}

function App() {
  const [mode, setMode] = useState("Prototype"),
    [ledger, setLedger] = useState(seed),
    [plan, setPlan] = useState(originalPlan),
    [ref, setRef] = useState(2),
    [device, setDevice] = useState("Mobile");
  const labels = refs.map((r, i) =>
    device === "Mobile" && i === 1 ? "Accounts menu" : r,
  );
  return (
    <>
      <header className="boardHead">
        <img src={window.assets.logo} alt="Econumo" />
        <div className="mode">
          {["Prototype", "Web references"].map((m) => (
            <button
              key={m}
              aria-pressed={mode === m}
              onClick={() => setMode(m)}
            >
              {m}
            </button>
          ))}
        </div>
      </header>
      <main>
        {mode === "Prototype" ? (
          <>
            <div className="phones">
              {Object.keys(tabs).map((p) => (
                <Phone
                  initial={p}
                  key={p}
                  ledger={ledger}
                  save={(t) => setLedger((l) => [t, ...l])}
                  {...{ plan, setPlan }}
                />
              ))}
            </div>
          </>
        ) : (
          <>
            <div className="boardTitle">
              <h1>Web references</h1>
              <span>Local demo · November 2026</span>
            </div>
            <div className="refNav" aria-label="Reference device">
              {["Mobile", "Desktop"].map((d) => (
                <button
                  key={d}
                  aria-pressed={d === device}
                  onClick={() => setDevice(d)}
                >
                  {d}
                </button>
              ))}
            </div>
            <div className="refNav">
              {labels.map((r, i) => (
                <button
                  aria-pressed={ref === i}
                  key={r}
                  onClick={() => setRef(i)}
                >
                  {r}
                </button>
              ))}
            </div>
            <img
              className={"reference " + (device === "Mobile" ? "phoneRef" : "")}
              src={window.assets.refs[(device === "Desktop" ? 5 : 0) + ref]}
              alt={
                device + " " + labels[ref] + " in the current web application"
              }
            />
          </>
        )}
      </main>
    </>
  );
}
export { seed, originalPlan, accounts, money, Sheet, Tile, txInfo };
const board = document.getElementById("root");
if (board) createRoot(board).render(<App />);
