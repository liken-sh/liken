# 106, An empty catalog for each test

Proposed and built on 2026-12-13.

## The cost of opening a catalog

In a local run of the operator's Go tests with race detection and
atomic coverage, opening test catalogs took 50 of the 182 CPU seconds
in the profile. Each test that needed a catalog asked SQLite to parse
the shipped schema and create every table and index.

## What each test owns

Build the empty database once per test process from the shipped
schema and the bookkeeping tables that stand in for cr-sqlite.
Save its bytes in memory. Restore a private, writable database for
each agent, with one connection for the life of that database.

Sharing a live database would let one test change another's rows.
Rolling back a transaction after a test would interfere with tests
that commit and observe changes. A checked-in database could fall
behind the schema. Only the bytes of the empty database are shared.
The first test to use the fixture can run under a fake clock, so
no connection or goroutine may outlive that test to serve another.

## What we measured

The isolation test writes a movie to one catalog and opens a second.
It checks that the second starts empty, the first still holds its
movie and both can store the same key. It failed when both agents
opened the same live database.

We profiled one local run of the main Go package before the change
and one after it, both with race detection and atomic coverage.
Elapsed time fell from 169.3 to 132.5 seconds. The two runs each
reported 95.2% statement coverage. Every test and subtest in the
first run passed again alongside the new isolation test. The full
Go check ran the same package in 132.9 seconds.
