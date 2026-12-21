Feature: Inspect a private preview
  Scenario: A rolling locator serves a different version
    Given a healthy PowerShell feed and Firefox advertising 120.0 but serving 121.0
    When I run the macOS worker offline
    Then the verified preview pins both files at their served versions
    And the conflicting Firefox statement has no digest or outstanding advertised version

  Scenario: One malformed feed cannot suppress the healthy target
    Given a healthy PowerShell feed and Firefox advertising 120.0 but serving 121.0
    When I run the macOS worker offline
    And I rerun with malformed Firefox data
    Then the Firefox cursor is unchanged and PowerShell still has a pin
    And the worker reports failed and bound targets separately

  Scenario: A rolling file lacks a binding
    Given a healthy PowerShell feed and Firefox advertising 120.0 but serving 121.0
    When inspection cannot establish the rolling version
    Then the worker reports pending and bound targets separately
