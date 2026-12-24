# Rules

What Sorin's Slices does, rule by rule. Each rule has an id, and the tests are named after the ids, so `go test ./... -run P7` runs the tests for P7.

- **Brief** means the rule is the exercise's own words.
- **Assumed** means the brief left it open and this is the decision. The README's Assumptions section explains them.

Each section has its own letter, and its rules are numbered from 1 with no gaps.

| Letter | Section |
|---|---|
| P | Pricing, and how money is held, shown and read |
| M | Menu |
| D | Promo codes. D is for discount, since P is taken. |
| T | Tip |
| O | The order |
| L | Lifecycle |
| R | Retries |
| A | The API, and the service's logs |

A new rule takes the next number in its section. A rule that's removed keeps its number retired, so a test's name never points at a different rule.

## Pricing

| Id | Rule | From |
|---|---|---|
| P1 | Money is whole cents, held as integers. Rates are basis points, so 1% is 100. There are no floats. | Assumed |
| P2 | A line's base price comes from the menu. A pizza's comes from its size: small $5.00, medium $7.00, large $12.00. | Brief |
| P3 | A topping costs its tier's rate times the line's base price: basic 8%, premium 11%. Nothing else changes it. Not the other toppings, the quantity, a discount, the tax or the tip. | Brief |
| P4 | Changing a line's size reprices every topping on it from the new base price. | Brief |
| P5 | A line's total is its base price plus its toppings, times its quantity. The subtotal is the sum of the lines. | Brief |
| P6 | The total is the subtotal, minus the discount, plus the tax, plus the tip. Every one of those amounts is zero or more, so a discount is never more than the subtotal. | Brief |
| P7 | Tax is 6.5% of the subtotal after the discount. The tip isn't taxed. | Brief, what's taxed assumed |
| P8 | Rounding is half up to the cent. It happens at five named steps and nowhere else: a topping's price, a percent discount, the tax, a percent tip and a dollar tip that's lowered (T5). | Assumed |
| P9 | One function prices an order. The builder and the service both run it, and the service's answer is the charge. | Assumed |
| P10 | The builder sends the total it showed. The service refuses an order whose total it doesn't agree with. | Assumed |
| P11 | Every amount shown to a person goes through one formatting function, as dollars and whole cents, like $8.33. The API sends amounts as whole cents. | Brief, one function assumed |
| P12 | Typed money is read strictly: an optional $, then digits, with an optional point and one or two more digits. Anything else is refused. The API refuses an amount that isn't a whole number. | Assumed |

## Menu

| Id | Rule | From |
|---|---|---|
| M1 | Items, sizes, topping tiers, toppings, the tax rate, the order limit and promo codes are menu data. Adding one changes the data and not the pricing code. | Brief |
| M2 | The service owns the menu. The builder fetches it when an order is started and prices with that copy. | Assumed |
| M3 | An item either has sizes, each with a base price, or has one base price and no sizes. Pricing treats both the same way. Pizza has sizes. | Assumed |
| M4 | The service checks the whole menu when it starts and won't start with a bad one. A bad one has a missing or empty value, a kind it doesn't know, a negative price or rate, a repeated id, an item that breaks M3, or a promo that conflicts with a code that isn't there. A rate of 0% is valid. | Assumed |
| M5 | The menu only changes when the service starts. | Assumed |

## Promo codes

| Id | Rule | From |
|---|---|---|
| D1 | ILOVEPIZZA takes 10% off the subtotal. | Brief |
| D2 | SAVE5 takes $5.00 off when the subtotal is over $20.00. Exactly $20.00 doesn't qualify. | Brief, "over" read strictly |
| D3 | Two codes that conflict can't be on one order. The second is refused and the first stays. SAVE5 and ILOVEPIZZA conflict. Codes that don't conflict can be used together, and each is worked out on the subtotal. | Brief, what happens assumed |
| D4 | A code whose conditions aren't met stays on the order but isn't applied, and the price says why. It applies again when the order qualifies. | Assumed |
| D5 | Codes ignore case and the spaces around them. An unknown code is refused. | Assumed |
| D6 | A promo is data: its conditions, its effect and the codes it conflicts with. | Brief |

## Tip

| Id | Rule | From |
|---|---|---|
| T1 | A tip is a dollar amount or a percentage. The customer can switch between them. | Brief |
| T2 | A dollar tip stays where it is when the order changes, except as T5 says. | Assumed |
| T3 | A percent tip is a percentage of the total bill, which is the subtotal after the discount, plus tax. It follows the order as it changes. | Brief, "total bill" assumed |
| T4 | A percent tip is a whole number from 0 to 100. A dollar tip is the same range in dollars: $0.00 up to the total bill. Anything outside is refused with a message that gives the range. | Assumed |
| T5 | When a change to the order leaves a dollar tip over the total bill, the builder lowers it to the same share of the new bill that it was of the bill before the change. It tells the customer the old and new tip. | Assumed |
| T6 | The customer can set the tip again any time the order can still be changed. | Brief |
| T7 | The service never changes a tip. It refuses one that's out of range. | Assumed |

## The order

| Id | Rule | From |
|---|---|---|
| O1 | An order that's sent has one or more lines. A line has an item, a size when the item has sizes, a quantity of one or more, and zero or more toppings. | Brief |
| O2 | A topping goes on a line once. | Assumed |
| O3 | An unknown item, size or topping is refused, and the message lists the valid ones. So is a missing size on an item that has sizes, and a size on an item that has none. | Brief |
| O4 | The description is laid out like a receipt. It gives each line's quantity, size and toppings, and every amount. | Brief, layout assumed |
| O5 | The problems with an order are worked out fresh from the order each time. The builder shows them after every change. The service lists every one when it refuses an order. | Assumed |
| O6 | A command the builder can't carry out is refused with a message, and the order doesn't change. | Brief |
| O7 | An order's subtotal is at most $1,000.00. The limit is menu data, and it's checked before anything is multiplied. | Assumed |

## Lifecycle

| Id | Rule | From |
|---|---|---|
| L1 | An order is Not Started, Started, Ready for Pickup, Delivered or Cancelled. | Brief, Cancelled assumed |
| L2 | Status moves forward one step at a time. A move that isn't allowed is refused, and the message names the ones that are. | Assumed |
| L3 | The customer can update or cancel an order only while it's Not Started. The kitchen moves an order forward and does nothing else to it. | Brief |
| L4 | Delivered and Cancelled are final. The restaurant is delivery only, so Ready for Pickup means ready for the driver, and every order goes from there to Delivered. | Assumed |
| L5 | An update replaces the whole order, and the service prices it again. The order keeps its ID, its key and its status. | Assumed |
| L6 | A stored order keeps the amounts it was charged. A later change to the menu doesn't touch it. | Assumed |
| L7 | Every status change is saved with its time, in the same transaction as the change. An order's history has its own route, and the order itself doesn't carry it. | Assumed |
| L8 | When two moves on one order arrive together, like a customer's cancel or update and a kitchen start, exactly one wins. The other is told why it lost. | Assumed |

## Retries

| Id | Rule | From |
|---|---|---|
| R1 | Sending with the same idempotency key always returns the same order. A retry never makes a second one. | Assumed |
| R2 | The order and its key are saved together. Two sends with one key at the same moment make one order. | Assumed |
| R3 | A key that's sent again with a different order is refused. | Assumed |
| R4 | The builder saves the draft and its key to disk before the first send. A draft that's sending can't be edited until the service answers. | Assumed |
| R5 | Repeating a move that's already happened succeeds and changes nothing. | Assumed |

## API

| Id | Rule | From |
|---|---|---|
| A1 | Every route lives under `/api/v1/`. | Assumed |
| A2 | Every error has the same shape: a code, a message and a list of details. | Assumed |
| A3 | The kitchen's routes sit under `/api/v1/kitchen/`. There's no sign-in. | Brief, grouping assumed |
| A4 | The routes are defined once, in code. `docs/openapi.json` and the README's API table are written from that, and the service serves the definition at `/api/v1/openapi.json`. | Assumed |
| A5 | An order ID is a random UUID, so it can't be guessed from another one. | Assumed |
| A6 | The service logs one JSON line for every request and every status change. An error is logged at error level. | Assumed |
