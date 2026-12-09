// Day 21 LeetCode — four mediums. Run: node solutions.js

// 238. Product of Array Except Self  — O(n) time, O(1) extra space (output array not counted)
// Pass 1 stores the product of everything LEFT of i; pass 2 multiplies in everything RIGHT of i.
function productExceptSelf(nums) {
  const n = nums.length, out = new Array(n).fill(1);
  let left = 1;
  for (let i = 0; i < n; i++) { out[i] = left; left *= nums[i]; }
  let right = 1;
  for (let i = n - 1; i >= 0; i--) { out[i] *= right; right *= nums[i]; }
  return out.map((x) => x + 0); // -0 + 0 === +0 : negative * 0 would otherwise leave a -0
}

// 435. Non-overlapping Intervals — O(n log n) time, O(1) extra space
// Greedy: sort by END time, keep the interval that finishes earliest, drop any that start before it ends.
function eraseOverlapIntervals(intervals) {
  if (!intervals.length) return 0;
  intervals.sort((a, b) => a[1] - b[1]);
  let end = intervals[0][1], removed = 0;
  for (let i = 1; i < intervals.length; i++) {
    if (intervals[i][0] < end) removed++;      // overlaps the kept one: remove it
    else end = intervals[i][1];                // fits: keep it, move the boundary
  }
  return removed;
}

// 981. Time Based Key-Value Store — set O(1), get O(log n)
// Timestamps arrive in increasing order, so each key's list is already sorted: binary search for the last ts <= query.
class TimeMap {
  constructor() { this.store = new Map(); }
  set(key, value, timestamp) {
    if (!this.store.has(key)) this.store.set(key, []);
    this.store.get(key).push([timestamp, value]);
  }
  get(key, timestamp) {
    const list = this.store.get(key);
    if (!list) return '';
    let lo = 0, hi = list.length - 1, ans = '';
    while (lo <= hi) {
      const mid = (lo + hi) >> 1;
      if (list[mid][0] <= timestamp) { ans = list[mid][1]; lo = mid + 1; }
      else hi = mid - 1;
    }
    return ans;
  }
}

// 207. Course Schedule — O(V + E) time and space
// Kahn's algorithm: repeatedly take courses with no remaining prerequisites. If we can't take all, there is a cycle.
function canFinish(numCourses, prerequisites) {
  const graph = Array.from({ length: numCourses }, () => []);
  const indegree = new Array(numCourses).fill(0);
  for (const [course, pre] of prerequisites) { graph[pre].push(course); indegree[course]++; }
  const queue = [];
  for (let i = 0; i < numCourses; i++) if (indegree[i] === 0) queue.push(i);
  let taken = 0;
  for (let head = 0; head < queue.length; head++) {
    taken++;
    for (const next of graph[queue[head]]) if (--indegree[next] === 0) queue.push(next);
  }
  return taken === numCourses;
}

// ---- tests ----
import assert from 'node:assert/strict';
assert.deepEqual(productExceptSelf([1, 2, 3, 4]), [24, 12, 8, 6]);
assert.deepEqual(productExceptSelf([-1, 1, 0, -3, 3]), [0, 0, 9, 0, 0]);
assert.equal(eraseOverlapIntervals([[1, 2], [2, 3], [3, 4], [1, 3]]), 1);
assert.equal(eraseOverlapIntervals([[1, 2], [1, 2], [1, 2]]), 2);
assert.equal(eraseOverlapIntervals([[1, 2], [2, 3]]), 0);
const tm = new TimeMap();
tm.set('foo', 'bar', 1);
assert.equal(tm.get('foo', 1), 'bar');
assert.equal(tm.get('foo', 3), 'bar');
tm.set('foo', 'bar2', 4);
assert.equal(tm.get('foo', 4), 'bar2');
assert.equal(tm.get('foo', 5), 'bar2');
assert.equal(tm.get('foo', 0), '');
assert.equal(tm.get('nope', 9), '');
assert.equal(canFinish(2, [[1, 0]]), true);
assert.equal(canFinish(2, [[1, 0], [0, 1]]), false);
assert.equal(canFinish(4, [[1, 0], [2, 1], [3, 2]]), true);
assert.equal(canFinish(1, []), true);
console.log('all LeetCode checks passed');
