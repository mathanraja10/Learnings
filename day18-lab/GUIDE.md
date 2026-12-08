# Day 18 – Cross-Stack Prep (React + Laravel) for Week 5 Rotation

Three parts: **Artisan CLI → Eloquent relationships → React composition**, then one worked example that ties them together (Laravel API → React UI).

---

## 1. Laravel Artisan CLI

Artisan is Laravel's command-line tool (`php artisan`). Everything you scaffold, migrate or debug goes through it.

### Discover
```bash
php artisan list                 # all commands
php artisan help migrate         # help for one command
php artisan about                # env, drivers, versions
php artisan route:list           # every route (add --path=api)
php artisan tinker               # REPL with the app booted
```

### Scaffold (the ones you'll use daily)
```bash
php artisan make:model Post -mfsc    # model + migration + factory + seeder + controller
php artisan make:model Post --all    # also policy + form requests
php artisan make:controller PostController --api --model=Post
php artisan make:request StorePostRequest
php artisan make:resource PostResource   # JSON transformer for APIs
php artisan make:migration add_slug_to_posts_table --table=posts
php artisan make:middleware EnsureIsAdmin
php artisan make:command SendDigest      # your own artisan command
```

### Database
```bash
php artisan migrate                  # run pending migrations
php artisan migrate:rollback --step=1
php artisan migrate:fresh --seed     # drop everything, re-migrate, seed (dev only!)
php artisan migrate:status
php artisan db:seed --class=PostSeeder
```

### Run / cache / queue
```bash
php artisan serve                    # dev server on :8000
php artisan queue:work               # process jobs
php artisan schedule:work            # run scheduler locally
php artisan optimize:clear           # clear config/route/view/cache in one go
php artisan config:cache && php artisan route:cache   # production only
php artisan storage:link
php artisan key:generate
```

### Writing a custom command
```php
// php artisan make:command PruneDrafts
class PruneDrafts extends Command
{
    protected $signature = 'posts:prune {--days=30 : Age in days}';
    protected $description = 'Delete draft posts older than N days';

    public function handle(): int
    {
        $count = Post::where('status', 'draft')
            ->where('created_at', '<', now()->subDays((int) $this->option('days')))
            ->delete();

        $this->info("Deleted {$count} drafts.");
        return self::SUCCESS;
    }
}
```
Run: `php artisan posts:prune --days=7`

**Interview points:** `make:*` stubs are customizable via `php artisan stub:publish`; never run `migrate:fresh` in prod; commands are the right place for cron/maintenance logic, not controllers.

---

## 2. Eloquent Relationships

### The map
| Relationship | Meaning | Foreign key lives on | Method |
|---|---|---|---|
| One-to-one | User has one Profile | `profiles.user_id` | `hasOne` / `belongsTo` |
| One-to-many | Post has many Comments | `comments.post_id` | `hasMany` / `belongsTo` |
| Many-to-many | Post ↔ Tag | pivot `post_tag` | `belongsToMany` |
| Has-one/many-through | Country → Posts via Users | intermediate table | `hasManyThrough` |
| Polymorphic | Comment on Post *or* Video | `commentable_id` + `commentable_type` | `morphMany` / `morphTo` |

### Migrations
```php
Schema::create('posts', function (Blueprint $t) {
    $t->id();
    $t->foreignId('user_id')->constrained()->cascadeOnDelete();
    $t->string('title');
    $t->text('body');
    $t->timestamps();
});

Schema::create('post_tag', function (Blueprint $t) {
    $t->foreignId('post_id')->constrained()->cascadeOnDelete();
    $t->foreignId('tag_id')->constrained()->cascadeOnDelete();
    $t->primary(['post_id', 'tag_id']);
});
```

### Models
```php
class User extends Model {
    public function posts(): HasMany   { return $this->hasMany(Post::class); }
    public function profile(): HasOne  { return $this->hasOne(Profile::class); }
}

class Post extends Model {
    public function author(): BelongsTo    { return $this->belongsTo(User::class, 'user_id'); }
    public function comments(): HasMany    { return $this->hasMany(Comment::class); }
    public function tags(): BelongsToMany  { return $this->belongsToMany(Tag::class)->withTimestamps(); }
}

class Comment extends Model {
    public function post(): BelongsTo { return $this->belongsTo(Post::class); }
}
```

### Using them
```php
$post->comments;                 // property  -> Collection (lazy loaded, runs a query)
$post->comments();               // method    -> relation builder, keep chaining
$post->comments()->where('approved', true)->latest()->get();

$post->comments()->create(['body' => 'Nice']);   // sets post_id for you
$post->tags()->sync([1, 2, 3]);                  // make pivot exactly these
$post->tags()->attach(4);  $post->tags()->detach(2);

User::has('posts', '>=', 3)->get();                       // existence
User::whereHas('posts', fn($q) => $q->where('title', 'like', '%PHP%'))->get();
User::withCount('posts')->get();                          // adds posts_count
```

### The N+1 problem (most-asked topic)
```php
// BAD: 1 query for posts + N queries for authors
foreach (Post::all() as $post) { echo $post->author->name; }

// GOOD: 2 queries
foreach (Post::with('author')->get() as $post) { echo $post->author->name; }

Post::with(['author:id,name', 'comments.user', 'tags'])->paginate(15);  // nested + column-limited
```
Catch it in dev: `Model::preventLazyLoading(! app()->isProduction());` in `AppServiceProvider::boot()`.

### Exposing to React: API Resource
```php
class PostResource extends JsonResource {
    public function toArray($request): array {
        return [
            'id'       => $this->id,
            'title'    => $this->title,
            'author'   => new UserResource($this->whenLoaded('author')),
            'comments' => CommentResource::collection($this->whenLoaded('comments')),
            'tags'     => $this->whenLoaded('tags', fn() => $this->tags->pluck('name')),
        ];
    }
}
// routes/api.php
Route::apiResource('posts', PostController::class);
// controller index()
return PostResource::collection(Post::with(['author','tags'])->latest()->paginate(10));
```
`whenLoaded` avoids accidentally triggering lazy loads while serializing.

---

## 3. React Component Composition

Core idea: **build UIs by combining small components instead of inheriting or adding boolean flags.**

### a) `children` – containment
```jsx
function Card({ children }) {
  return <div className="card">{children}</div>;
}

<Card><h2>Hello</h2><p>Any content here</p></Card>
```

### b) Slots via props
```jsx
function Layout({ header, sidebar, children }) {
  return (
    <div className="layout">
      <header>{header}</header>
      <aside>{sidebar}</aside>
      <main>{children}</main>
    </div>
  );
}
<Layout header={<Nav />} sidebar={<Filters />}><PostList /></Layout>
```

### c) Specialization by composition (not inheritance)
```jsx
function Button({ variant = 'primary', ...rest }) {
  return <button className={`btn btn-${variant}`} {...rest} />;
}
const DangerButton = (props) => <Button variant="danger" {...props} />;
```

### d) Compound components (shared state through Context)
Avoids prop explosion like `<Tabs showIcons hasBorder vertical ...>`.
```jsx
const TabsContext = createContext(null);

function Tabs({ defaultValue, children }) {
  const [value, setValue] = useState(defaultValue);
  return <TabsContext value={{ value, setValue }}>{children}</TabsContext>; // React 19: <Context> as provider
}
Tabs.List  = ({ children }) => <div role="tablist">{children}</div>;
Tabs.Tab   = ({ value, children }) => {
  const ctx = use(TabsContext);                      // React 19 `use`; older: useContext
  return <button role="tab" aria-selected={ctx.value === value}
                 onClick={() => ctx.setValue(value)}>{children}</button>;
};
Tabs.Panel = ({ value, children }) => (use(TabsContext).value === value ? <div role="tabpanel">{children}</div> : null);

<Tabs defaultValue="posts">
  <Tabs.List><Tabs.Tab value="posts">Posts</Tabs.Tab><Tabs.Tab value="tags">Tags</Tabs.Tab></Tabs.List>
  <Tabs.Panel value="posts"><PostList /></Tabs.Panel>
  <Tabs.Panel value="tags"><TagList /></Tabs.Panel>
</Tabs>
```

### e) Render props / list composition
```jsx
function DataList({ items, renderItem, empty = <p>Nothing here</p> }) {
  return items.length ? <ul>{items.map(i => <li key={i.id}>{renderItem(i)}</li>)}</ul> : empty;
}
<DataList items={posts} renderItem={p => <PostCard post={p} />} />
```

### f) Custom hooks – compose *logic*
```jsx
function usePosts(page = 1) {
  const [state, setState] = useState({ data: [], loading: true, error: null });
  useEffect(() => {
    const ac = new AbortController();
    fetch(`/api/posts?page=${page}`, { signal: ac.signal, headers: { Accept: 'application/json' } })
      .then(r => r.ok ? r.json() : Promise.reject(new Error(r.status)))
      .then(json => setState({ data: json.data, loading: false, error: null }))
      .catch(e => e.name !== 'AbortError' && setState({ data: [], loading: false, error: e }));
    return () => ac.abort();
  }, [page]);
  return state;
}
```

### Rules of thumb
- Prefer composition over boolean-prop flags (`<Card header footer compact bordered>` → compose pieces).
- Lift state up only as far as needed; use Context for shared compound state, not as a global store.
- Keep components presentational where possible; put fetching in hooks or a parent container.
- Always set a stable `key` (use `id`, not array index) in lists.

---

## 4. Putting it together: Laravel API → React

```
Browser (React)  ──GET /api/posts──▶  routes/api.php ─▶ PostController@index
                                          └─ Post::with(['author','tags'])  (Eloquent, eager loaded)
                 ◀──JSON (PostResource)──
```

```jsx
function PostsPage() {
  const { data, loading, error } = usePosts();
  if (loading) return <p>Loading…</p>;
  if (error)   return <p>Failed to load.</p>;

  return (
    <Layout header={<h1>Blog</h1>} sidebar={<TagFilter />}>
      <DataList items={data} renderItem={p => (
        <Card>
          <h2>{p.title}</h2>
          <small>by {p.author.name}</small>
          <div>{p.tags.map(t => <span key={t} className="tag">{t}</span>)}</div>
        </Card>
      )} />
    </Layout>
  );
}
```

### Quick-start (local)
```bash
composer create-project laravel/laravel blog && cd blog
php artisan make:model Post -mfc --api
php artisan make:model Tag -m
php artisan make:resource PostResource
php artisan migrate --seed
php artisan serve                       # API on :8000

npm create vite@latest web -- --template react && cd web
npm i && npm run dev                    # React on :5173 (proxy /api → :8000 in vite.config.js)
```
CORS: allow `http://localhost:5173` in `config/cors.php`, or use the Vite proxy.

---

## 5. Self-check questions (Week 5 rotation)
1. Difference between `$post->comments` and `$post->comments()`?
2. What causes N+1, and how do `with()`, `withCount()` and `preventLazyLoading()` help?
3. Where does the foreign key live for `hasMany` vs `belongsToMany`? What does `sync()` do vs `attach()`?
4. When would you write a custom Artisan command instead of a controller action?
5. Why is `children`/slots composition better than inheritance or many boolean props?
6. How do compound components share state without prop drilling?
7. Why use `whenLoaded` in an API Resource?

## 6. Checklist
- [ ] Ran `php artisan list`, `route:list`, `tinker`
- [ ] Created models with `make:model -mfc` and wrote 1-to-many + many-to-many
- [ ] Reproduced and fixed an N+1 with `with()`
- [ ] Built a `Card`, `Layout` and compound `Tabs` component
- [ ] Connected React to the Laravel API and rendered related data
