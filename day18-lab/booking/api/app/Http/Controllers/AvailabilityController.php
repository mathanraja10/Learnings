<?php

namespace App\Http\Controllers;

use App\Http\Resources\AvailabilityResource;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\DB;

class AvailabilityController extends Controller
{
    public function index(Request $request)
    {
        abort_unless($request->user()->isProvider(), 403);

        return AvailabilityResource::collection(
            $request->user()->availabilities()->orderBy('day_of_week')->orderBy('start_time')->get()
        );
    }

    // Replace the whole weekly schedule in one go.
    public function update(Request $request)
    {
        abort_unless($request->user()->isProvider(), 403);

        $data = $request->validate([
            'slots'               => ['present', 'array', 'max:21'],
            'slots.*.day_of_week' => ['required', 'integer', 'between:0,6'],
            'slots.*.start_time'  => ['required', 'date_format:H:i'],
            'slots.*.end_time'    => ['required', 'date_format:H:i', 'after:slots.*.start_time'],
        ]);

        DB::transaction(function () use ($request, $data) {
            $request->user()->availabilities()->delete();
            $request->user()->availabilities()->createMany($data['slots']);
        });

        return $this->index($request);
    }
}
