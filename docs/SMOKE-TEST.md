# Smoke test

A run of the two programs by hand, from an empty database to a delivered order. It takes about five minutes and three terminals, all in the repo's folder.

It checks that the main paths work together. It doesn't check every rule. The automated tests do that, and `make check` runs them.

## Setup

- **Terminal 1** runs the order service.
- **Terminal 2** is the customer, in the order builder.
- **Terminal 3** is the kitchen.

The builder saves the order it's building to `~/.slices/draft.json`. The service keeps its orders in `slices.db` in the repo's folder. To start clean, stop both programs and delete those two files.

## 1. Start the service

Terminal 1:

```sh
make run
```

It prints one JSON line that says the order service is listening on `localhost:8080`. Leave it running.

## 2. Build an order

Terminal 2:

```sh
make order
```

Then type these at the `>` prompt. The total prints after each one.

| Type | Total it prints |
|---|---|
| `menu` | The menu, with no total. |
| `add medium pepperoni bacon` | $8.87 |
| `qty 1 2` | $17.74 |
| `add large` | $30.52 |
| `promo ILOVEPIZZA` | $27.47 |
| `tip 15%` | $31.59 |
| `print` | The receipt below. |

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

## 3. Try input that should be refused

Still in terminal 2. Each one prints a message and leaves the total at $31.59.

| Type | What it says |
|---|---|
| `promo SAVE5` | SAVE5 can't be used with ILOVEPIZZA, which is on your order. |
| `tip 101%` | A tip of 101% is outside the range. |
| `tip three` | "three" isn't an amount. |
| `add huge` | "huge" isn't a size or something on the menu. |
| `topping add 1 pepperoni` | Line 1 already has pepperoni. |

## 4. Send it

Terminal 2:

```text
send
```

It prints the order's ID, that the restaurant will charge $31.59, and a status of Not Started.

## 5. See it in the kitchen

Terminal 3:

```sh
make kitchen ARGS="list"
```

It prints the order's ID, Not Started, $31.59 and the two lines. Copy the ID for the steps below.

## 6. Change the order before the kitchen starts

Terminal 2:

```text
tip 5
send
```

- `tip 5` prints a total of $32.47 and says the restaurant doesn't have the change yet.
- `send` says the changes are with the restaurant, at $32.47.

Terminal 3, to see the new total:

```sh
make kitchen ARGS="list"
```

## 7. The kitchen can't skip a step

Terminal 3, with the ID from step 5:

```sh
make kitchen ARGS="delivered <id>"
```

It's refused. A Not Started order can only move to Started or Cancelled.

## 8. Start it, then try to cancel

Terminal 3:

```sh
make kitchen ARGS="start <id>"
```

Terminal 2:

```text
cancel
add small
```

- `cancel` is refused. The order is Started, so it can no longer be cancelled.
- `add small` is refused too, since the order can no longer be changed.

## 9. Finish the order

Terminal 3:

```sh
make kitchen ARGS="ready <id>"
make kitchen ARGS="delivered <id>"
```

Terminal 2:

```text
status
```

It prints Delivered, and a timeline of Not Started, Started, Ready for Pickup and Delivered with the time of each.

## 10. Cancel a new order

Terminal 2:

```text
new
add small
send
cancel
```

- `add small` prints $5.33.
- `cancel` says the order is cancelled and you won't be charged.

Terminal 3:

```sh
make kitchen ARGS="list"
```

It shows two orders: the first Delivered, the second Cancelled.

## 11. Retry after the service goes away

Terminal 2:

```text
new
add large
```

Terminal 1: press `Ctrl-C` to stop the service.

Terminal 2:

```text
send
add small
```

- `send` says no answer came back, and that sending again can't make a second order.
- `add small` is refused. The order can't be changed until it's known if the restaurant has it.

Terminal 1:

```sh
make run
```

Terminal 2:

```text
send
quit
```

`send` now prints the order's ID and a charge of $12.78.

Terminal 3:

```sh
make kitchen ARGS="list"
```

It shows three orders. The retried one is there once. The first two are still there, so the orders were kept while the service was stopped.

## 12. Run the automated tests

Any terminal:

```sh
make check
```

It ends with `e2e: the two programs work together`.
