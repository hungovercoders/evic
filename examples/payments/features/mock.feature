@mock
Feature: Settlement, before the API is written
  evic mock publishes events made from asyncapi/payments.yaml (mock.http),
  and evic catches them as it would the API's (events.http). Run me with:
  evic mock --contracts examples/payments/asyncapi --every 0

  Background:
    Given I am watching for events

  Scenario: The mock publishes the event a test asks for
    When the service publishes a PaymentSettled event with paymentId "p-77aa"
    Then a PaymentSettled event is published for paymentId "p-77aa"
    And the response body "$.count" is "1"
    And the response body "$.events[0].source" is "evic-mock"
    And the response body "$.events[0].data.currency" is "GBP"
    And the response body "$.events[0].valid" is "true"

  Scenario: An event that breaks the contract is caught as invalid
    When the service publishes a PaymentCancelled event with paymentId "not-an-id"
    And I list the events
    Then the response body "$.events[0].valid" is "false"

  Scenario: Every payload the mock makes fits its contract
    When I list what the mock can publish
    Then the response body "$.types[0].valid" is "true"
    And the response body "$.types[1].valid" is "true"
