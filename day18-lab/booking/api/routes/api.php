<?php

use App\Http\Controllers\AppointmentController;
use App\Http\Controllers\AuthController;
use App\Http\Controllers\AvailabilityController;
use App\Http\Controllers\NotificationController;
use App\Http\Controllers\ServiceController;
use Illuminate\Support\Facades\Broadcast;
use Illuminate\Support\Facades\Route;

// public
Route::post('/register', [AuthController::class, 'register']);
Route::post('/login', [AuthController::class, 'login']);
Route::get('/services', [ServiceController::class, 'index']);
Route::get('/services/{service}', [ServiceController::class, 'show']);
Route::get('/services/{service}/slots', [ServiceController::class, 'slots']);

// needs a Sanctum bearer token
Route::middleware('auth:sanctum')->group(function () {
    Route::get('/user', fn (\Illuminate\Http\Request $r) => $r->user()->only('id', 'name', 'email', 'role'));
    Route::post('/logout', [AuthController::class, 'logout']);

    // provider: manage services + weekly availability
    Route::post('/services', [ServiceController::class, 'store']);
    Route::put('/services/{service}', [ServiceController::class, 'update']);
    Route::delete('/services/{service}', [ServiceController::class, 'destroy']);
    Route::post('/services/{service}/image', [ServiceController::class, 'uploadImage']);
    Route::delete('/services/{service}/image', [ServiceController::class, 'removeImage']);
    Route::get('/availability', [AvailabilityController::class, 'index']);
    Route::put('/availability', [AvailabilityController::class, 'update']);

    // appointments (booking, history, reschedule, cancel)
    Route::get('/appointments', [AppointmentController::class, 'index']);
    Route::post('/appointments', [AppointmentController::class, 'store']);
    Route::patch('/appointments/{appointment}', [AppointmentController::class, 'update']);
    Route::post('/appointments/{appointment}/review', [AppointmentController::class, 'review']);
    Route::post('/appointments/{appointment}/cancel', [AppointmentController::class, 'cancel']);

    // Reverb private channels authorise here with the same bearer token
    Broadcast::routes(['middleware' => ['auth:sanctum']]);

    Route::get('/notifications', [NotificationController::class, 'index']);
    Route::post('/notifications/read', [NotificationController::class, 'markAllRead']);
});
