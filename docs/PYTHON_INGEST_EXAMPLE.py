"""Add videos to Kantaap through the private API (create the key in Admin panel > Api)."""
import requests

API = "https://api.domain.com"
HEAD = {"X-API-Key": "kt_xxxxx.yyyyyyyy"}

print(requests.get(f"{API}/api/v1/structure", headers=HEAD, timeout=20).json())  # ids of categories, tabs, sections

movie = {
    "title": "Example Movie", "type": "movie", "scope": "home", "tab": "", "sections": [],
    "thumb": "https://cdn.example.com/poster.jpg", "orient": "v", "description": "Story ...",
    "tags": ["action", "hindi"], "year": 2024, "quality": "1080p", "language": "Hindi",
    "url": "https://domain.com/watch/abc123", "enabled": True,
}
print(requests.post(f"{API}/api/v1/videos", json=movie, headers=HEAD, timeout=20).json())

series = {**movie, "title": "My Series", "type": "series", "url": "", "seasons": [
    {"n": 1, "title": "Season 1", "episodes": [
        {"n": 1, "title": "Pilot", "url": "https://domain.com/watch/s1e1"},
        {"n": 2, "title": "Second", "url": "https://domain.com/watch/s1e2"}]}]}
print(requests.post(f"{API}/api/v1/videos", json=series, headers=HEAD, timeout=20).json())
