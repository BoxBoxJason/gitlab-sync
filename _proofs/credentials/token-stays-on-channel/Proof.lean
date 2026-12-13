/-!
A redirected request keeps the instance token only on the host of the first
request, and never over plain http when the first request used https.

Model: hosts are compared already case-folded. `keeps` is `sameSecureChannel`,
evaluated by `net/http` for every hop against the first request. The download
scope only removes the token from more requests.
-/

inductive Scheme where
  | http
  | https
  deriving DecidableEq

structure Url where
  scheme : Scheme
  host : String

def keeps (first next : Url) : Bool :=
  first.host == next.host && (first.scheme != .https || next.scheme == .https)

theorem token_stays_on_host (first next : Url) (h : keeps first next = true) :
    next.host = first.host := by
  simp [keeps] at h; exact h.1.symm

theorem token_never_downgraded (first next : Url) (h : keeps first next = true)
    (secure : first.scheme = .https) : next.scheme = .https := by
  simp [keeps, secure] at h; exact h.2
