# Inter-Plugin Protocol: Open Finance & Receivables Choreography

## 1. Problem: The Double-Credit & Misattribution Hazard

In an integrated financial ledger system:
1. **Plugin Open Finance** mirrors real bank accounts (e.g., Sicredi, Itaú). Every time a deposit enters the bank statement, its default behavior is:
   $$\text{Midaz: } \texttt{@external/BRL:openfinance} \longrightarrow \texttt{@merchant/bank\_sicredi}$$
2. **Plugin Receivables** ingests card sales across multiple acquirers (SumUp, PagBank). On sale creation ($D+0$), it records:
   $$\text{Midaz: } \texttt{@acquirer/sumup} \overset{\text{pending: true}}{\longrightarrow} \texttt{@merchant/receivables}$$

If both plugins operate in silos without coordination:
* When the acquirer pays the merchant, the money hits the merchant's bank account.
* Open Finance perceives an incoming credit and blindly credits `@merchant/bank_sicredi` from `@external/BRL:openfinance`.
* **The Result:** The money is credited in `@merchant/bank_sicredi`, but the future claims in `@merchant/receivables` remain pending forever, causing balance inflation and loss of financial traceability.

---

## 2. Solution: The Multi-Tenant Mother Account & Inter-Plugin Handshake

To prevent this collision and eliminate cross-tenant leakage, the two plugins communicate via two primary synchronization points:

```mermaid
sequenceDiagram
    autonumber
    participant OF as Plugin Open Finance
    participant REC as Plugin Receivables
    participant MID as Midaz Ledger
    participant ARC as Arcv reconciler

    Note over OF,MID: D+X Bank Statement Sync
    OF->>OF: Fetch new transaction (R$ 250.10 from SumUp)
    OF->>MID: Post it on arrival (@external/BRL -> @merchant/bank_sicredi, date of the bank)
    opt Credit on a connection with reconciliation_enabled
        OF->>OF: Status AWAITING_RECONCILIATION
        ARC->>OF: GET awaiting deposits
        ARC->>REC: GET /v1/installments
        alt Paired with receivables
            ARC->>REC: POST /v1/internal/settlements
            REC->>MID: Write-off (N receivables -> @external/BRL + fee subaccount)
            REC->>OF: POST /v1/internal/transactions/mark-processed
        else Not the money of sales
            ARC->>OF: POST /v1/internal/transactions/{id}/post (posts nothing)
        end
    end
```

Midaz is the source of truth of what moved: each bank line is there from the moment it arrives. A deposit of sales has two
transactions, the deposit and the write-off, and together they leave the balances as a transfer from the receivables to the
bank account would. Both plugins must run the versions that agree on this: go up with the two together and the reconciler stopped.

---

## 3. Account Hierarchy Model in Midaz

Every merchant profile is represented by a **Mother Account** in Midaz with native `parentAccountId` subaccounts:

```json
{
  "mother_account": {
    "id": "01948df2-mother-0001",
    "alias": "@merchant_alpha",
    "name": "Alpha Comércio Ltda",
    "cnpj": "12.345.678/0001-99"
  },
  "subaccounts": [
    {
      "alias": "@merchant_alpha/receivables",
      "parentAccountId": "01948df2-mother-0001",
      "type": "creditCard",
      "description": "Accrued future receivables agenda"
    },
    {
      "alias": "@merchant_alpha/receivables/fees",
      "parentAccountId": "01948df2-mother-0001",
      "type": "deposit",
      "description": "Tariffs, deductions, and acquirer machine rentals"
    },
    {
      "alias": "@merchant_alpha/bank_sicredi",
      "parentAccountId": "01948df2-mother-0001",
      "type": "checking",
      "description": "Mirrored Sicredi bank account"
    }
  ]
}
```

---

## 4. The Inter-Plugin ACK Handshake Endpoint

Tells Open Finance which transaction wrote off the sales a deposit paid:

* **Endpoint:** `POST /v1/internal/transactions/mark-processed`
* **Payload:**
```json
{
  "bankTransactionId": "OFP-SICREDI-998877",
  "midazTransactionCode": "MIDAZ-MULTI-777"
}
```
* **Behavior:** Records the code and the status `SETTLED_VIA_RECEIVABLES` next to the deposit. Nothing is posted.
