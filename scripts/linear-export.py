#!/usr/bin/env python3
"""Saves a Linear workspace's issues to a file that Tiimi can import (Settings > Import, or `tk tiimi import`).

    LINEAR_API_KEY=lin_api_... python3 scripts/linear-export.py [--team ENG] [--out linear.json]

Create the key in Linear under Settings > Account > Security & access > Personal API keys (read access is all this
needs). It is read from the environment, not the command line, so it does not end up in your shell history. It is sent
only to Linear, over https, to read your issues; this script never changes anything in Linear and never stores the key.
Tiimi itself never sees it: Tiimi only reads the file this writes.

Standard library only. At most --limit issues are written (default 5000, the most Tiimi imports at once); use --team to
split a larger workspace by team and import the files one after another.
"""
import argparse, json, os, sys, urllib.error, urllib.request

QUERY = """
query Issues($first: Int!, $after: String, $filter: IssueFilter) {
  issues(first: $first, after: $after, filter: $filter, includeArchived: false) {
    nodes {
      id identifier url title description priority createdAt updatedAt
      state { name type }
      labels { nodes { name } }
      assignee { name email }
      creator { name email }
      parent { id }
    }
    pageInfo { hasNextPage endCursor }
  }
}
"""


def fetch(endpoint, key, variables):
    req = urllib.request.Request(endpoint, data=json.dumps({'query': QUERY, 'variables': variables}).encode(),
                                 headers={'Content-Type': 'application/json', 'Authorization': key, 'User-Agent': 'tiimi-linear-export'})
    try:
        with urllib.request.urlopen(req, timeout=60) as r:
            body = json.load(r)
    except urllib.error.HTTPError as e:
        sys.exit(f'Linear answered {e.code}. ' + ('Check the API key.' if e.code in (400, 401, 403) else 'Try again in a minute.'))
    except (urllib.error.URLError, TimeoutError) as e:
        sys.exit(f'Could not reach Linear: {e}')
    if body.get('errors'):
        sys.exit('Linear refused the request: ' + '; '.join(str(e.get('message', e)) for e in body['errors'])[:300])
    return body['data']['issues']


def main():
    ap = argparse.ArgumentParser(description=__doc__.split('\n')[1], formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument('--team', help="only this team, by its key (the letters before the number, e.g. ENG)")
    ap.add_argument('--out', default='linear.json')
    ap.add_argument('--limit', type=int, default=5000)
    ap.add_argument('--endpoint', default='https://api.linear.app/graphql', help=argparse.SUPPRESS)
    a = ap.parse_args()
    key = os.environ.get('LINEAR_API_KEY', '').strip()
    if not key:
        sys.exit('Set LINEAR_API_KEY (a personal API key from Linear: Settings > Account > Security & access).')
    if not a.endpoint.startswith('https://') and not a.endpoint.startswith('http://127.0.0.1'):
        sys.exit('The endpoint must be https.')
    variables = {'first': 50, 'after': None, 'filter': {'team': {'key': {'eq': a.team}}} if a.team else None}
    nodes, truncated = [], False
    while True:
        page = fetch(a.endpoint, key, variables)
        nodes += page['nodes']
        if len(nodes) >= a.limit:
            truncated = page['pageInfo']['hasNextPage'] or len(nodes) > a.limit
            nodes = nodes[:a.limit]
            break
        if not page['pageInfo']['hasNextPage']:
            break
        variables['after'] = page['pageInfo']['endCursor']
        print(f'  {len(nodes)} issues so far…', file=sys.stderr)
    fd = os.open(a.out, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)  # your issues are private: owner-only
    with os.fdopen(fd, 'w') as f:
        json.dump({'nodes': nodes}, f)
    print(f'Wrote {len(nodes)} issues to {a.out}.')
    if truncated:
        print(f'There are more than {a.limit}. Tiimi imports that many at once; run again with --team to split the rest.', file=sys.stderr)
        sys.exit(2)


if __name__ == '__main__':
    main()
