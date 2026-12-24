<h1 align="center">Sorin's Slices</h1>
<p align="center">An order builder and the order service for Sorin's favorite pizza establishment.</p>
<p align="center"><sub>Go · SQLite</sub></p>
<p align="center">
  <a href="https://github.com/AlyssaDeeb/SorinsSlices/actions/workflows/check.yml"><img src="https://github.com/AlyssaDeeb/SorinsSlices/actions/workflows/check.yml/badge.svg" alt="check"></a>
  <img src="https://img.shields.io/badge/Go-1.26-4a1b2d?logo=go&logoColor=white" alt="Go 1.26">
</p>

The builder is a command-line program for the customer. The service is its own process, and the two talk over HTTP.

- [Getting Started](#getting-started)
- [Testing](#testing)
- [API](#api)
- [Assumptions](#assumptions)
- [Design](#design)
- [AI usage](#ai-usage)
- [Tests](#tests)
- [Architecture](#architecture)
- [Additional documentation](#additional-documentation)

## Getting Started

**Prerequisites:** Go 1.26 or newer.

**Running the application:**

```sh
make run                          # terminal 1: the order service, on localhost:8080
make order                        # terminal 2: the order builder
make kitchen ARGS="list"          # the restaurant's side: every order sent in, with its ID
make kitchen ARGS="start <id>"    # move one forward by its ID: start, ready or delivered
```

- **`make run` is the seed.** The service loads the menu from `internal/menu/menu.json` when it starts, checks it, and makes `slices.db` if it isn't there.
- **The builder is a prompt.** It prints the new total after every command.

| Command | What it does |
|---|---|
| `add <size> [toppings]` | Adds a pizza. |
| `remove <line>` | Takes a line off. |
| `size <line> <size>` | Changes a line's size. |
| `qty <line> <number>` | Changes how many. |
| `topping add\|remove <line> <topping>` | Changes a line's toppings. |
| `tip <amount>` or `tip <number>%` | Sets the tip, in dollars or as a percentage. |
| `promo <code>` and `promo remove` | Adds or clears a promo code. |
| `print` | Prints the order like a receipt. |
| `send` | Sends the order, or sends the changes to one that's placed. |
| `status` and `cancel` | Checks on the order, or cancels it. |
| `new` | Starts another order. |
| `menu`, `help` and `quit` | Shows the menu, shows the commands, or leaves. The order is saved. |

```text
2 x Medium pizza                  $16.66
    pepperoni, bacon
1 x Large pizza                   $12.00
    no toppings

Subtotal                          $28.66
ILOVEPIZZA, 10% off               -$2.87
Tax, 6.5%                          $1.68
Tip, 15%                           $4.12
Total                             $31.59
```

## Testing

```sh
make check    # everything: formatting, vet, tests with the race detector, coverage and the two-process run
make test     # only the tests
```

## API

<!-- BEGIN GENERATED: api -->
| Route | Who | What it does |
|---|---|---|
| `GET /api/v1/openapi.json` | Anyone | This API's definition, in OpenAPI. |
| `GET /api/v1/menu` | Customer | The menu the builder prices with. |
| `POST /api/v1/orders` | Customer | Sends an order and returns its ID. |
| `GET /api/v1/orders/{id}` | Customer | The order and its status. |
| `GET /api/v1/orders/{id}/history` | Customer | Every status the order has had, with the time of each. |
| `PUT /api/v1/orders/{id}` | Customer | Replaces the order, while it's Not Started. |
| `POST /api/v1/orders/{id}/cancel` | Customer | Cancels it, while it's Not Started. |
| `GET /api/v1/kitchen/orders` | Kitchen | Lists the orders. |
| `POST /api/v1/kitchen/orders/{id}/advance` | Kitchen | Moves an order to the next status. |
<!-- END GENERATED: api -->

The full definition is [docs/openapi.json](docs/openapi.json). It opens in any OpenAPI viewer, like Swagger's editor.

### Send an order

```sh
curl -X POST localhost:8080/api/v1/orders \
  -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: 5f0c2c9e-6d1b-4a57-9a51-2f6f3f1f7b10' \
  -d '{
    "lines": [
      {"item": "pizza", "size": "medium", "quantity": 2, "toppings": ["pepperoni", "bacon"]},
      {"item": "pizza", "size": "large", "quantity": 1, "toppings": []}
    ],
    "promo_codes": ["ILOVEPIZZA"],
    "tip": {"mode": "percent", "value": 15},
    "shown_total_cents": 3159
  }'
```

```json
{
  "id": "8b0f6e0a-3c1d-4b7e-9a45-0d2f6c1e7a93",
  "status": "not_started",
  "status_label": "Not Started",
  "order": {
    "lines": [
      {"item": "pizza", "size": "medium", "quantity": 2, "toppings": ["pepperoni", "bacon"]},
      {"item": "pizza", "size": "large", "quantity": 1, "toppings": []}
    ],
    "promo_codes": ["ILOVEPIZZA"],
    "tip": {"mode": "percent", "value": 15}
  },
  "price": {
    "lines": [
      {
        "name": "Medium pizza",
        "quantity": 2,
        "base_cents": 700,
        "toppings": [
          {"id": "pepperoni", "name": "pepperoni", "cents": 56},
          {"id": "bacon", "name": "bacon", "cents": 77}
        ],
        "unit_cents": 833,
        "total_cents": 1666
      },
      {
        "name": "Large pizza",
        "quantity": 1,
        "base_cents": 1200,
        "toppings": [],
        "unit_cents": 1200,
        "total_cents": 1200
      }
    ],
    "promos": [
      {"code": "ILOVEPIZZA", "describe": "10% off", "applied": true, "discount_cents": 287}
    ],
    "subtotal_cents": 2866,
    "discount_cents": 287,
    "tax_cents": 168,
    "bill_cents": 2747,
    "tip_cents": 412,
    "total_cents": 3159
  }
}
```

- **`Idempotency-Key`** is the retry key. Sending the same key again returns the same order.
- **`shown_total_cents`** is the total the builder showed the customer. The service prices the order itself and refuses it if the two differ.

### Check on an order

```sh
curl localhost:8080/api/v1/orders/8b0f6e0a-3c1d-4b7e-9a45-0d2f6c1e7a93
```

It returns the order in the same shape as above, with its status now.

### Order history

```sh
curl localhost:8080/api/v1/orders/8b0f6e0a-3c1d-4b7e-9a45-0d2f6c1e7a93/history
```

```json
{
  "id": "8b0f6e0a-3c1d-4b7e-9a45-0d2f6c1e7a93",
  "status": "ready_for_pickup",
  "status_label": "Ready for Pickup",
  "history": [
    {"status": "not_started", "at": "2026-01-02T18:00:00Z"},
    {"status": "started", "at": "2026-01-02T18:04:10Z"},
    {"status": "ready_for_pickup", "at": "2026-01-02T18:19:42Z"}
  ]
}
```

It returns every status the order has had, oldest first, with the time of each. The builder's `status` command prints this.

### Change an order

```sh
curl -X PUT localhost:8080/api/v1/orders/8b0f6e0a-3c1d-4b7e-9a45-0d2f6c1e7a93 \
  -H 'Content-Type: application/json' \
  -d '{
    "lines": [
      {"item": "pizza", "size": "medium", "quantity": 2, "toppings": ["pepperoni", "bacon"]},
      {"item": "pizza", "size": "large", "quantity": 1, "toppings": []}
    ],
    "promo_codes": ["ILOVEPIZZA"],
    "tip": {"mode": "dollars", "value": 500},
    "shown_total_cents": 3247
  }'
```

- It takes the whole order. Here the tip goes from 15% to $5.00.
- The service prices it again and returns the order with its new price.
- It only works while the order is Not Started.

### Cancel an order

```sh
curl -X POST localhost:8080/api/v1/orders/8b0f6e0a-3c1d-4b7e-9a45-0d2f6c1e7a93/cancel
```

It returns the order with a status of `cancelled`. It only works while the order is Not Started.

### List the orders

```sh
curl localhost:8080/api/v1/kitchen/orders
```

This is the kitchen's. It returns `{"orders": [...]}`, oldest first, each one in the same shape as above.

### Move an order forward

```sh
curl -X POST localhost:8080/api/v1/kitchen/orders/8b0f6e0a-3c1d-4b7e-9a45-0d2f6c1e7a93/advance \
  -H 'Content-Type: application/json' -d '{"to": "started"}'
```

This is the kitchen's too. `to` is `started`, `ready_for_pickup` or `delivered`, one step at a time. It returns the order with its new status.

### Errors

Every error has one shape.

```json
{
  "error": {
    "code": "not_allowed",
    "message": "This order is Started, so it can no longer be cancelled.",
    "details": [
      "Your order is already Started, and changes are no longer allowed.",
      "A Started order can only move to Ready for Pickup."
    ]
  }
}
```

| Status | Notes |
|---|---|
| 201 | The order was made. |
| 200 | Everything else that worked, and a retry that returns an order made earlier. |
| 404 | No order has that ID, or there's nothing at that address. |
| 409 | The move isn't allowed from the order's status, the totals don't agree, or the retry key was used for a different order. |
| 422 | The request is wrong. Every problem is listed in `details`. |
| 500 | Something failed in the service. Nothing was changed. |

## Assumptions

### Prices and toppings

- **A topping's price is calculated from the plain pizza's base price for its size.** On a medium, each basic topping is $0.56 and each premium topping is $0.77.
- **Changing a pizza's size changes the price of its toppings too.**
- **A topping goes on a pizza once.** There's no double pepperoni. Light, normal and extra would come as a later feature.
- **Amounts are rounded half up to the cent.** Today's toppings all land on whole cents, so this matters for tax, discounts and tips, and for any size added later.
- **An order can't be more than $1,000.00** before the discount, tax and tip. The brief sets no limit. I picked one so the service has a stated edge, and the amount is a setting in the menu data.

### Tax

- **"6.5% of the total order" is 6.5% of the order after the discount.** A restaurant's own promo lowers the price that's taxed.
- **The tip isn't taxed.**
- **There's one tax rate.** Tax by location would come later.

### Tips

- **"A percentage of the total bill" means the order after the discount, with tax.** Some restaurants tip on the amount before tax. I went with the brief's wording.
- **A tip is from 0% to 100% of the bill.** A dollar tip has the same range in dollars, so a $40.00 tip on a $30.00 bill is refused with a message that gives the range.
- **A percent tip is a whole number.** A customer who wants an exact amount can switch to dollars.
- **A percent tip moves with the order.** A dollar tip stays where the customer set it.
- **If the order shrinks under a dollar tip, the builder lowers the tip** to the same share of the new bill, and tells the customer both amounts. A $20.00 tip on a $30.00 bill becomes $5.33 on an $8.00 bill.
- **The customer can change the tip**, or switch between dollars and percent, any time the order can still be changed.

### Promo codes

- **"Over $20" means more than $20.00.** Exactly $20.00 doesn't get SAVE5.
- **SAVE5's $20 is the price of the pizzas and toppings**, before the discount, tax and tip.
- **The two codes can't be used together.** The second one is refused with a message that names the one that's on. `promo remove` clears it, so the customer can switch. Which codes conflict is menu data, so a later code could be allowed beside another.
- **A code that stops qualifying stays on the order but takes nothing off.** The customer sees what's missing: "SAVE5 is on your order but isn't taking anything off yet. It needs an order over $20.00." It takes effect again when the order qualifies. Every code works this way.
- **Codes ignore capitals and spaces around them.**
- **A discount is never more than the order.**

### Building an order

- **An order needs at least one item before it can be sent.**
- **Typed money is read strictly.** "3" and "3.50" work. "3.505", "-1" and "three" are refused.
- **A command that can't be done changes nothing**, and says why.
- **An order with problems lists all of them.** The list is worked out again after every change, so a fixed problem is gone.
- **The written description is laid out like a receipt.**
- **The order being built is saved on the customer's computer**, so closing the terminal doesn't lose it.

### Sending and retrying

- **A retry never makes a second order.** The customer gets the same order ID back.
- **While the builder is waiting to hear if an order went through, the order can't be edited.** The customer never changes an order without knowing if the restaurant has it.
- **The customer is never charged a total they didn't see.** If the service works out a different total, it refuses the order and the builder shows the new one.
- **An order ID is a UUID**, so one can't be guessed from another. There's no sign-in, so the ID is all that protects an order.

### Order status

- **Cancelled is a fifth status.** The brief lists four, and I added cancelled.
- **Status moves forward one step at a time.** An order can't jump from Not Started to Ready for Pickup. A move that isn't allowed is refused, with the ones that are.
- **Changing an order replaces the whole order**, and the service prices it again.
- **Only the customer cancels.** The kitchen only moves an order forward.
- **The restaurant is delivery only.** Ready for Pickup means the order is ready for the driver to pick up. Every order goes from Ready for Pickup to Delivered.
- **Delivered and Cancelled are final.**
- **Moving the order to a state it is already at has no effect.**
- **The restaurant's side is a command.** It calls an endpoint on the service. There are no timers.
- **Nothing is charged.** A cancelled order only tells the customer they won't be.
- **There's no sign-in.** The kitchen's routes are grouped under `/api/v1/kitchen/`, which is what a kitchen role would unlock.

### The menu

- **The menu only changes when the service restarts.** There's no menu editing, as the brief says.
- **The service won't start with a bad menu**, like one with a missing price.
- **A placed order keeps the prices it was charged** when the menu changes.
- **A menu item doesn't have to have sizes.** Every pizza does. The model also allows an item with one price and no size, so a real menu would fit.

## Design

### Money and pricing

> How do you represent money and calculate the order total? Where is pricing logic located, and does it run in the order builder, the order service, or both? Why?

- **Money is whole cents, held as integers.** Rates are basis points. Nothing is a float.
- **The total is the subtotal, minus the discount, plus tax, plus tip.** Rounding is half up, at five named steps.
- **One function prices an order.** It takes a menu and an order and returns every amount.
- **It runs in both programs.** The builder runs it on every change, so the total updates without a network call.
- **The service's answer is the charge.** It prices the order again from its own menu and never trusts a total it was sent.
- **The builder sends the total it showed.** If the service's total differs, it refuses the order.

Running the same code on both sides is what makes the totals match. The check covers the case where they don't, like a builder holding an old menu.

### Extending the menu

> How does your design handle adding a new size, topping category, or promo code, including a promo that has its own conditions and conflicts with other promos?

- **The menu is one data file**, owned by the service. The builder fetches it.
- **A new size** is a row with a base price. **A new topping** is a row that names its category.
- **A new topping category** is a row with a rate.
- **A new promo code** is a row with a condition, an effect and the codes it conflicts with. SAVE5 is "subtotal over $20.00", "$5.00 off" and "conflicts with ILOVEPIZZA".
- **The pricing function doesn't know the name of any size, topping or code.** It reads rates, conditions and effects from the menu.
- **A new kind of condition needs code**, like "only on Tuesdays". It's one small function, registered by name. The pricing function doesn't change.

### Lifecycle

> How does your order lifecycle work? Walk through a customer retrying a submission after a timeout, and a customer trying to cancel at the moment the kitchen starts the order. What guarantees do you make, and how does your implementation provide them?

```mermaid
stateDiagram-v2
    state "Not Started" as NotStarted
    state "Ready for Pickup" as Ready
    [*] --> NotStarted: customer sends
    NotStarted --> NotStarted: customer updates
    NotStarted --> Started: kitchen
    Started --> Ready: kitchen
    Ready --> Delivered: kitchen
    NotStarted --> Cancelled: customer cancels

    classDef waiting fill:#ebe6dd,stroke:#8d8775,color:#2a2320
    classDef cooking fill:#f2e7c6,stroke:#b7840c,color:#2a2320
    classDef ready fill:#dde9de,stroke:#40735d,color:#2a2320
    classDef done fill:#4a1b2d,stroke:#4a1b2d,color:#fff7f2
    classDef stopped fill:#f1dccf,stroke:#b75117,color:#2a2320
    class NotStarted waiting
    class Started cooking
    class Ready ready
    class Delivered done
    class Cancelled stopped
```

**A retry after a timeout**

1. The builder saves the order and a retry key to disk, then sends both.
2. The service saves the order and the key in one transaction. The reply is lost.
3. The builder times out. It still has the key, so it sends the same thing again.
4. The service finds the key and returns the order it already made.

The guarantee is one order per key. The key is unique in the database, so two retries that land together still make one order.

**A cancel as the kitchen starts**

1. The cancel and the start arrive together.
2. Each one is the same write: change the status only if it's still Not Started.
3. SQLite runs one write at a time, so exactly one finds Not Started.
4. The other changes nothing, and is told the order's real status.

The guarantee is that an order is never both cancelled and started. The kitchen never makes a pizza the customer was told is cancelled.

### Scope

> What did you deliberately cut or fake to stay in the timebox, and what would you build next?

**Scope Definition**

- **The restaurant is a CLI command.** There's no kitchen screen.
- **Nothing is charged**, so there are no refunds.
- **The menu is a file.** It changes when the service restarts.
- **Retry keys never expire.**
- **No accounts.** A customer who deletes the draft file or changes computers can't get back to an order.
- **No Docker.** `make run` starts the service with the menu loaded.

**Future Work/Out of Scope**

- **The kitchen cancelling an order**, with a reason the customer sees.
- **Timers.** Cancel an order the kitchen hasn't started in 15 minutes, and flag one that's been Started for 30.
- **Refunded**, as a status after Cancelled, once there are real payments.
- **Menu editing**, behind a kitchen role: marking a topping as out, turning a promo off, changing prices.
- **Versioned menu items**, so a receipt points at the version it was sold at.
- **Opening hours**, with a manual open or closed switch.
- **Topping amounts**, tax by location, and an order limit the restaurant sets.
- **Retry keys that expire**, in a shared cache like Redis once the service runs as more than one copy.

## AI usage

I utilized Claude Code Fable 5.2 for this task. I have it configured with my preferred language, architecture, and structure, which I leveraged to create the shape of this project, which includes things like the Makefile and test floors.

I started by defining the rules, requirements, service breakdown and test cases that I wanted covered. Before any code was written, I created a plan that Claude executed on after it was reviewed. All code is AI generated.

An example of AI output that I rejected was the error codes and context displayed to the user. It was initially written to be usable to someone running the application with knowledge of its systems, but if this were a real application, errors that give the user actionable context are more important to me.

I validated running the application by hand and doing happy path for creating a basic order from the customer side and from the kitchen side. This validation checked basic functionality and did not go into manual testing against all requirements.

## Tests

- **The total is always the subtotal, minus the discount, plus tax, plus tip, and every amount is zero or more.** It's the number the customer pays.
- **The builder and the service give the same total for the same order, and the service refuses a total it doesn't agree with.** The brief's own rule.
- **The total is right after every kind of change: adding, removing, resizing, toppings, quantity, tip and promo.** "Watches the total update" has to be true for each one.
- **Rounding is half up, at amounts just under, on and just over half a cent.** Rounding errors show up at half a cent.
- **A topping is priced on the base, and a size change reprices it.** It's an easy pricing rule to get wrong.
- **Tax is on the discounted order, and the tip isn't taxed.** It's an assumption, so it's tested.
- **A tip works in dollars and in percent, switches between them, stays in range, and rounds right when it's lowered.** Both modes are required, and the lowered tip has its own rounding.
- **Both codes work, SAVE5 is checked at $20.00 and $20.01, and the two are refused together.** A wrong discount is a wrong charge.
- **An order of $1,000.00 is accepted, and one cent more is refused.** A limit is tested at its edge.
- **Every amount prints as dollars and whole cents.** The brief requires it, and one function makes it checkable.
- **Typed money is read strictly, and the API refuses an amount of the wrong type.** Bad input shouldn't become a price.
- **The description reads like a receipt and matches the order.** It's a requirement of its own.
- **An empty order can't be sent, and each kind of problem has a test that catches it.** Every refusal should be on purpose.
- **A new size, category, promo or sizeless item prices correctly from data alone.** It proves the extensibility claim.
- **A bad menu stops the service from starting.** Every price comes from the menu.
- **For every pair of statuses, an allowed move works and any other is refused with the allowed ones named.** An order can't end up somewhere it shouldn't be.
- **A cancel or an update against a kitchen start has exactly one winner, run many times.** The race guarantee.
- **Sending with the same key makes one order, including two sends at the same moment.** The retry guarantee.
- **A send that times out is retried by the builder with the same key.** The guarantee needs the builder to do its part.
- **Repeating a move changes nothing.** A retry has to be safe for every call.
- **A read in the middle of an update sees the order before it or after it.** An order is stored across several tables, and a half-updated one would show the wrong lines for its total.

### Untested

- **The service going down in the middle of a send.** The order and its key are saved in one transaction, so it's either all there or not. A test that kills the service and restarts it would prove that, and so would tests for the races around a shutdown.
- **Any order of building gives the same total.** The tests use fixed sequences, not every sequence.
- **An update never changes the order's ID, key or status.**
- **A placed order keeps its prices when the menu changes.**
- **An order ID can't be guessed.**
- **Two customers' programs changing one order at the same moment.**
- **Two copies of the service sharing one database.**
- **A log line for every request.** One test reads the log. Nothing checks every route writes one.
- **Load**, and how many orders a second it can take.

## Architecture

```mermaid
flowchart LR
    customer([Customer]) --> builder["Order builder<br/>slices"]
    staff([Kitchen staff]) --> kitchen["Kitchen commands<br/>slices kitchen"]
    builder == "HTTP" ==> service["Order service<br/>orderservice"]
    kitchen == "HTTP" ==> service
    builder -.-> pricing["Pricing<br/>one function"]
    service -.-> pricing
    builder --> draft[("draft.json")]
    service --> db[("slices.db")]

    classDef person fill:#dde9de,stroke:#40735d,color:#2a2320
    classDef program fill:#4a1b2d,stroke:#4a1b2d,color:#fff7f2
    classDef shared fill:#eddee4,stroke:#4a1b2d,color:#2a2320
    classDef stored fill:#f2e7c6,stroke:#b7840c,color:#2a2320
    class customer,staff person
    class builder,kitchen,service program
    class pricing shared
    class draft,db stored
```

The dotted arrows are the same Go code, compiled into both programs.

## Additional documentation

I like visual artifacts and often create them while designing to help me think. These are what I would likely put in Confluence if I were working on a task, but I have added them to the repo for me because they help me stay organized.

| Document | What it's for |
|---|---|
| [docs/DESIGN.md](docs/DESIGN.md) | The full architecture, the data model, the draft file, the status history, the logs and both walk-throughs as diagrams. |
| [docs/RULES.md](docs/RULES.md) | Every rule the code follows, each with an id. The tests are named after the ids, so `go test ./... -run P4` runs the tests for one rule. |
| [docs/openapi.json](docs/openapi.json) | The API's definition, written from the code. |
| [docs/SMOKE-TEST.md](docs/SMOKE-TEST.md) | The manual smoke test: every command, in order, and which terminal it goes in. |
