<?php

namespace App\Http\Controllers;

use App\Http\Requests\StoreServiceRequest;
use App\Http\Resources\ServiceResource;
use App\Models\Service;
use App\Services\SlotService;
use Carbon\Carbon;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;

class ServiceController extends Controller
{
    // Public catalogue. Providers can pass ?mine=1 (with token) to see their own incl. inactive.
    public function index(Request $request)
    {
        $query = Service::with('provider')->orderBy('name');

        if ($request->boolean('mine') && ($user = $request->user('sanctum'))) {
            $query->where('provider_id', $user->id);
        } else {
            $query->where('active', true);
        }

        return ServiceResource::collection($query->get());
    }

    public function show(Service $service)
    {
        return new ServiceResource($service->load('provider'));
    }

    public function store(StoreServiceRequest $request)
    {
        Gate::authorize('create', Service::class);

        $service = $request->user()->services()->create($request->validated());

        return (new ServiceResource($service->refresh()->load('provider')))->response()->setStatusCode(201);
    }

    public function update(StoreServiceRequest $request, Service $service)
    {
        Gate::authorize('update', $service);
        $service->update($request->validated());

        return new ServiceResource($service->load('provider'));
    }

    public function destroy(Service $service)
    {
        Gate::authorize('delete', $service);
        $service->delete();

        return response()->noContent();
    }

    // GET /services/{service}/slots?date=2026-12-10
    public function slots(Request $request, Service $service, SlotService $slots)
    {
        $data = $request->validate(['date' => ['required', 'date_format:Y-m-d']]);

        return ['data' => $slots->forDate($service, Carbon::parse($data['date']))];
    }
}
