# Design

The detail behind the README's write-up. The brief didn't ask for this page.

## Architecture

```mermaid
flowchart LR
    customer([Customer])
    staff([Kitchen staff])

    subgraph cli["slices, cmd/slices"]
        builder["Order builder<br/>internal/builder"]
        kitchen["Kitchen commands"]
    end

    draft[("draft.json<br/>the order being built<br/>and its retry key")]

    pricing["internal/pricing<br/>the one pricing function"]

    subgraph svc["Order service, cmd/orderservice, localhost:8080"]
        api["internal/api<br/>/api/v1 routes, validation, errors"]
        menu["internal/menu<br/>items, sizes, toppings, tax rate, promos"]
        order["internal/order<br/>order, lines, status moves"]
        store["internal/store<br/>orders, retry keys, status history"]
    end

    db[("slices.db<br/>SQLite")]

    customer --> builder
    staff --> kitchen
    builder --> draft

    builder == "get menu, send, status, update, cancel" ==> api
    kitchen == "list, advance status" ==> api

    builder -.-> pricing
    api -.-> pricing

    api --> menu
    api --> order
    order --> store
    store --> db
```

| Arrow | Meaning |
|---|---|
| Thick | HTTP and JSON over the network. It's the only way the two programs talk. |
| Dotted | The same Go code, compiled into both programs. |
| Thin | Used directly: a person at a terminal, a call inside one program, or a file it reads and writes. |

## Packages

- **internal/menu.** Items, sizes, topping tiers, toppings, the tax rate and promo codes, all as data, and the check that the data is sound.
- **internal/money.** Whole cents: rounding, the one function that prints an amount and the one that reads a typed one.
- **internal/pricing.** Prices an order from a menu. Whole cents and basis points, with no floats.
- **internal/order.** The order, its lines and the status moves that are allowed.
- **internal/api.** The `/api/v1` routes, the validation and the one error shape.
- **internal/store.** Orders, retry keys and the status history, in SQLite.
- **internal/builder.** The order being built: the draft, the commands, the receipt and the list of problems.
- **cmd/slices** and **cmd/orderservice.** They read flags and start things.

## Data model

<!-- BEGIN GENERATED: data-model -->
```mermaid
erDiagram
    MENU ||--o{ ITEM : items
    ITEM ||--o{ SIZE : sizes
    MENU ||--o{ TIER : tiers
    MENU ||--o{ TOPPING : toppings
    MENU ||--o{ PROMO : promos
    PROMO ||--o| RULE : condition
    PROMO ||--o| RULE : effect
    ORDERS ||--o{ ORDER_LINES : has
    ORDERS ||--o{ LINE_TOPPINGS : has
    ORDERS ||--o{ ORDER_PROMOS : has
    ORDERS ||--o{ STATUS_CHANGES : has

    SIZE {
        string id
        string name
        int base_cents
    }
    ITEM {
        string id
        string name
        int base_cents
    }
    TIER {
        string id
        string name
        int rate_bp
    }
    TOPPING {
        string id
        string name
        string tier
    }
    RULE {
        string kind
        int amount
    }
    PROMO {
        string code
        string_list conflicts_with
    }
    MENU {
        int tax_rate_bp
        int max_subtotal_cents
    }
    ORDERS {
        string id PK
        string idempotency_key
        string request_hash
        string status
        string tip_mode
        int tip_value
        int subtotal_cents
        int discount_cents
        int tax_cents
        int bill_cents
        int tip_cents
        int total_cents
        string created_at
        string updated_at
    }
    ORDER_LINES {
        string order_id PK
        int position PK
        string item_id
        string size_id
        string name
        int quantity
        int base_cents
        int unit_cents
        int total_cents
    }
    LINE_TOPPINGS {
        string order_id PK
        int position PK
        int slot PK
        string topping_id
        string name
        int cents
    }
    ORDER_PROMOS {
        string order_id PK
        int slot PK
        string code
        string describe
        int applied
        int discount_cents
        string reason
    }
    STATUS_CHANGES {
        string order_id PK
        int seq PK
        string status
        string at
    }
```
<!-- END GENERATED: data-model -->

- **The menu is data.** It lives in `internal/menu/menu.json` and is never stored with the orders.
- **An order keeps the amounts it was charged.** Each line and topping holds its own price in cents, so a stored order never needs the menu to be read back.

## Menu

<!-- BEGIN GENERATED: menu -->
| Item | Base | Basic topping (8%) | Premium topping (11%) |
|---|---|---|---|
| Small pizza | $5.00 | $0.40 | $0.55 |
| Medium pizza | $7.00 | $0.56 | $0.77 |
| Large pizza | $12.00 | $0.96 | $1.32 |

- **Basic:** pepperoni, sausage, extra cheese, onions, black olives, green peppers.
- **Premium:** bacon, chicken, garlic, artichoke hearts, sun-dried tomatoes, pineapple.
- **Tax:** 6.5%.
- **ILOVEPIZZA:** 10% off. It can't be used with SAVE5.
- **SAVE5:** $5.00 off. It needs an order over $20.00. It can't be used with ILOVEPIZZA.
- **Largest order:** $1,000.00 before the discount, tax and tip.
<!-- END GENERATED: menu -->

- **The service owns the menu.** The builder asks for it with `GET /api/v1/menu` when an order is started, and keeps that copy in the draft.
- **It's defined once.** Nothing about it is written into the builder, so there's no second copy to drift.
- **An item can have sizes or not.** Pizza has three. An item with one price and no size prices the same way: its toppings are a share of its base price.
- **The service checks the menu when it starts.** A missing value, a kind it doesn't know or a negative rate stops it, with a message that names the row.

## Money

- **One function turns cents into what a person reads.** Every amount on screen goes through it, so $8.33 is never printed as 8.3 or 833.
- **Money is whole cents from the moment it's worked out**, so there's nothing to round on the way out. All the rounding happens at the five named steps in pricing.
- **The order limit is checked before anything is multiplied**, so a huge quantity is refused and never worked out.

## Lifecycle

<!-- BEGIN GENERATED: lifecycle -->
```mermaid
stateDiagram-v2
    state "Not Started" as NotStarted
    state "Started" as Started
    state "Ready for Pickup" as ReadyforPickup
    state "Delivered" as Delivered
    state "Cancelled" as Cancelled

    [*] --> NotStarted: customer sends the order
    NotStarted --> NotStarted: customer updates the order
    NotStarted --> Started: kitchen starts it
    Started --> ReadyforPickup: kitchen marks it ready
    ReadyforPickup --> Delivered: kitchen delivers it
    NotStarted --> Cancelled: customer cancels
    Delivered --> [*]
    Cancelled --> [*]
```
<!-- END GENERATED: lifecycle -->

- **The statuses are an enum in code**, with one table of the moves that are allowed. Everything else is refused.
- **The customer can update or cancel only while it's Not Started.**
- **The kitchen only moves an order forward.**
- **Delivered and Cancelled are final.**

## Status history

- **Every status change saves a row**: the order, the new status and the time. The first row is Not Started, saved with the order.
- **The row and the status change are one transaction.** So the history can't say something the order doesn't.
- **It has its own route**, `GET /api/v1/orders/{id}/history`. An order doesn't carry its history, so checking on one stays small. `status` in the builder reads the route and prints a timeline.
- **A move that's refused or repeated saves nothing.** The history only ever holds moves that happened.

## Draft

The builder saves the order being built to `~/.slices/draft.json` after every change. The draft holds:

- The lines, the tip and the promo codes.
- The menu the builder fetched.
- A retry key, made once when the order is started.
- Where the order is: building, sending or placed. Once it's placed, the order ID too.

It's on disk, so closing the terminal in the middle of a send doesn't lose the order or its key. Each save writes a new file and swaps it in, so a crash in the middle of a save can't leave half a file.

## Problems

- **The problems with an order are worked out fresh from the order every time.** Nothing is stored, so the list can't go stale.
- **The builder shows what's left after every change.** The service runs the same check on a send and lists every problem in its refusal.
- **A command that can't be done is different.** An unknown topping is refused on the spot, and the order doesn't change.

## Retries

```mermaid
sequenceDiagram
    participant B as Order builder
    participant D as draft.json
    participant S as Order service
    participant DB as slices.db

    B->>D: mark the draft as sending
    B->>S: POST /api/v1/orders with key K
    S->>DB: save the order and K together
    S--xB: the reply is lost
    Note over B: Timed out. The draft still says sending.
    B->>S: POST /api/v1/orders with key K again
    S->>DB: K is already there
    S-->>B: the same order and the same ID
    B->>D: mark the draft as placed
```

- **The key is saved before the first send.** So the retry always carries the same key, even after a crash.
- **The order and its key are saved in one transaction**, and the key is unique. Two retries that land together still make one order.
- **A draft that's sending can't be edited.** `send` tries again until the service answers.
- **The same key with a different order is refused.**
- **Update, cancel and the kitchen's moves are safe to retry too.** An update replaces the whole order. A cancel or a status move that's already happened succeeds and changes nothing.

For one service on one SQLite file, keeping the key in the same transaction as the order is the strong choice. The key and the order are saved together or not at all. A separate cache can't promise that, so even with Redis the order's own database would keep the last word.

## Races

```mermaid
sequenceDiagram
    participant C as Order builder
    participant K as Kitchen
    participant S as Order service
    participant DB as slices.db

    C->>S: cancel the order
    K->>S: start the order
    S->>DB: set Started where status is Not Started
    DB-->>S: 1 row changed
    S->>DB: set Cancelled where status is Not Started
    DB-->>S: 0 rows changed
    S-->>K: the order is Started
    S-->>C: refused, the kitchen already started it
```

- **Both moves are the same kind of write:** change the status only if it's still Not Started.
- **SQLite runs one write at a time**, so exactly one of them finds Not Started. The other changes nothing.
- **The one that loses gets a clear answer** with the order's real status.
- **An update races the same way.** It only saves if the order is still Not Started.

The retry key and this write are two different tools. The key stops a second order. The write settles who wins.

## Logs

- The service writes one JSON line for every request and every status change, with the order ID, the route, the result and how long it took.
- An error is written at error level with the same fields.
- The lines go to standard output, where a collector like OpenTelemetry's would pick them up. Nothing here ships them anywhere.

## Generated sections

Some parts of the docs are written by the code, between `GENERATED` markers.

| Part | Where | Written from |
|---|---|---|
| The API table | README | The one table of routes in `internal/api` |
| `docs/openapi.json` | Its own file | The same table of routes |
| The data model | This page | The store's tables and the menu's types |
| The menu table | This page | `internal/menu/menu.json` |
| The lifecycle chart | This page | The table of allowed status moves in `internal/order` |

- `make docs` writes them again. It uses Go's standard library and nothing else.
- `make lint` fails when a generated part doesn't match the code.

The architecture chart and the README's two small charts are drawn by hand. They show how the parts relate, and there's no single place in the code that says that.
