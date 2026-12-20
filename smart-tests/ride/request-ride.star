# Smart test: a rider requests a ride and a driver gets assigned.
#
# This exercises the whole dispatch path: frontend -> Kafka -> driver -> route,
# with each step writing a notification to Redis that the frontend serves back
# on /notifications. Run it on any sandbox that changes one of those services.
#
# The checks hold the invariants (the ride is accepted, a driver is assigned).
# capture=True lets SmartDiff compare sandbox and baseline traffic. Driver IDs
# and ETAs are random on both sides, so SmartDiff may report differences there;
# those are informational and do not fail the run.

FRONTEND = "http://frontend.hotrod-istio.svc:8080"

# A fresh session per run, so the baseline and sandbox executions never read
# each other's notifications.
SESSION = random.randint(100000, 999999)

res = http.post(
    url=FRONTEND + "/dispatch",
    json_body={"sessionID": SESSION, "requestID": 1, "pickupLocationID": 1, "dropoffLocationID": 731, "carType": "XL"},
    capture=True,
    name="requestRide",
)

ck = smart_test.check("ride-request-accepted")
if res.status_code != 200:
    ck.error("bad status code: {}", res.status_code)

# The driver is assigned asynchronously. Poll the rider's notifications until
# the "arriving in" message shows up.
assigned = None
for attempt in range(20):
    sleep(1)
    notes = http.get(url=FRONTEND + "/notifications?sessionID={}&cursor=0".format(SESSION))
    if notes.status_code != 200:
        continue
    for n in notes.json().get("notifications", []):
        if "arriving in" in n["body"]:
            assigned = n["body"]
    if assigned:
        break

# One captured read of the final notifications, for SmartDiff.
http.get(
    url=FRONTEND + "/notifications?sessionID={}&cursor=0".format(SESSION),
    capture=True,
    name="riderNotifications",
)

ck = smart_test.check("driver-assigned")
if not assigned:
    ck.error("no driver was assigned within 20s (session {})", SESSION)
else:
    print("rider sees:", assigned)
