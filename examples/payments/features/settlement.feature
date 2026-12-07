Feature: Settlement
  apic calls the payments API (payments.http); evic catches what it
  publishes (events.http). Run me with: task test:integration

  Background:
    Given I am watching for events

  Scenario: Settling a payment publishes PaymentSettled
    Given a payment of 25.50 GBP is taken
    When the payment is settled
    Then a PaymentSettled event is published for paymentId "{{paymentId}}"
    And the response body "$.count" is "1"
    And the response body "$.events[0].source" is "payments-api"
    And the response body "$.events[0].data.amount" is "25.5"
    And the response body "$.events[0].valid" is "true"

  Scenario: Cancelling a payment publishes no PaymentSettled
    Given a payment of 10 EUR is taken
    When the payment is cancelled
    Then a PaymentCancelled event is published for paymentId "{{paymentId}}"
    And no PaymentSettled event is published for paymentId "{{paymentId}}"
    And the response body "$.absent.held" is "true"

  Scenario: A payment nobody settles publishes nothing
    Given a payment of 5 USD is taken
    Then no PaymentSettled event is published for paymentId "{{paymentId}}"
    When I list the events
    Then the response body "$.count" is "0"
