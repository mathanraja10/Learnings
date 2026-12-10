<?php

namespace App\Http\Controllers;

use App\Http\Requests\StoreServiceRequest;
use App\Http\Resources\ServiceResource;
use App\Models\Service;
use App\Services\SlotService;
use Carbon\Carbon;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Storage;

class ServiceController extends Controller
{
    // Public catalogue. Providers can pass ?mine=1 (with token) to see their own incl. inactive.
    public function index(Request $request)
    {
        $query = Service::with('provider')->withAvg('reviews', 'rating')->withCount('reviews')->orderBy('name')
            ->when($request->query('search'), fn ($q, $term) => $q->where('name', 'like', '%'.addcslashes($term, '%_\\').'%'));

        if ($request->boolean('mine') && ($user = $request->user('sanctum'))) {
            $query->where('provider_id', $user->id);
        } else {
            $query->where('active', true);
        }

        // paginate() makes the resource collection add `links` and `meta` (current_page, last_page, total ...)
        $perPage = min(max($request->integer('per_page', 6), 1), 24);

        return ServiceResource::collection($query->paginate($perPage)->withQueryString());
    }

    public function show(Service $service)
    {
        return new ServiceResource($service->loadAvg('reviews', 'rating')->loadCount('reviews')->load('provider'));
    }

    public function store(StoreServiceRequest $request)
    {
        Gate::authorize('create', Service::class);

        $data = $request->safe()->except('image');
        if ($request->hasFile('image')) {
            $data['image'] = $request->file('image')->store('services', 'public');
        }
        $service = $request->user()->services()->create($data);

        return (new ServiceResource($service->refresh()->load('provider')))->response()->setStatusCode(201);
    }

    public function update(StoreServiceRequest $request, Service $service)
    {
        Gate::authorize('update', $service);
        $service->update($request->safe()->except('image'));

        return new ServiceResource($service->load('provider'));
    }

    public function destroy(Service $service)
    {
        Gate::authorize('delete', $service);
        $this->forgetImage($service);
        $service->delete();

        return response()->noContent();
    }

    // POST /services/{service}/image  (multipart, field "image") replaces the picture
    public function uploadImage(Request $request, Service $service)
    {
        Gate::authorize('update', $service);
        $request->validate(['image' => ['required', 'image', 'mimes:jpg,jpeg,png,webp', 'max:2048']]);

        $this->forgetImage($service);
        $service->update(['image' => $request->file('image')->store('services', 'public')]);

        return new ServiceResource($service->load('provider'));
    }

    public function removeImage(Service $service)
    {
        Gate::authorize('update', $service);
        $this->forgetImage($service);
        $service->update(['image' => null]);

        return new ServiceResource($service->load('provider'));
    }

    private function forgetImage(Service $service): void
    {
        if ($service->image) {
            Storage::disk('public')->delete($service->image);
        }
    }

    // GET /services/{service}/slots?date=2026-12-10
    public function slots(Request $request, Service $service, SlotService $slots)
    {
        $data = $request->validate(['date' => ['required', 'date_format:Y-m-d']]);

        return ['data' => $slots->forDate($service, Carbon::parse($data['date']))];
    }
}
