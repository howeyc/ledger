# Import

We can import transactions in CSV format, and product ledger transactions.
Transactions are classified using best-likely match based on payee descriptions.
Matches do not need to be exact matches, it's based on probability determined
by learning from existing transactions. The more existing transactions in your
ledger file, the better the matches will be.

## Example

Example transactions from your credit card csv download.

`$ cat transactions.csv`

Let's run our import, making sure to specify the correct date-format to match
the CSV file.

Run `ledger -f ledger.dat --date-format "01/02/06" import MasterCard transactions.csv`

`$ ledger -f ledger.dat --date-format "01/02/06" import MasterCard transactions.csv`

These are not written to our ledger file, just displayed. Once we are satisfied
with the transactions we can write them to our ledger file by
running `ledger -f ledger.dat --date-format "01/02/06" import MasterCard transactions.csv >> ledger.dat`

## Amounts and dates

Amounts can have a sign before or after the number, a currency sign before it,
and commas between thousands: `1,250.00`, `-4.50`, `4.50-` and `$899.99`.
Parentheses mean negative, `(45.00)` is `-45.00`. An empty amount is zero.

The decimal separator has to be a point. Amounts such as `1.250,00` and `12,50`
are not imported, and neither is `1,250`, as it can also mean `1.25`.

If an amount can not be read, or a date does not match the date-format, nothing
is imported. The rows are listed with their line number, so you can correct them
and run the import again:

```
transactions.csv:4: unable to read Amount "1.250,00"
transactions.csv:9: unable to read Transaction Date "2022-01-23" with date format "01/02/06"
```
