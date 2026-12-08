<?php

namespace App\Http\Controllers;

use Illuminate\Http\Request;

class NotificationController extends Controller
{
    public function index(Request $request)
    {
        return ['data' => $request->user()->notifications()->latest()->limit(30)->get()->map(fn ($n) => [
            'id' => $n->id,
            'message' => $n->data['message'],
            'kind' => $n->data['kind'],
            'read' => $n->read_at !== null,
            'created_at' => $n->created_at->diffForHumans(),
        ])];
    }

    public function markAllRead(Request $request)
    {
        $request->user()->unreadNotifications->markAsRead();

        return response()->noContent();
    }
}
