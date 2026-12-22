using System;
using System.IO;
using System.Threading;

class Sample
{
    private static readonly Sample instance = new Sample();

    void EmptyCatch()
    {
        try
        {
            Work();
        }
        catch (IOException e) // want: code/empty-catch
        {
        }
    }

    void EmptyCatchWithoutBinding()
    {
        try
        {
            Work();
        }
        catch (IOException) // want: code/empty-catch
        {
        }
    }

    void EmptyBareCatch()
    {
        try // want: code/empty-catch code/broad-except
        {
            Work();
        }
        catch
        {
        }
    }

    void EmptyCatchBeforeFinally()
    {
        try
        {
            Work();
        }
        catch (IOException e) // want: code/empty-catch
        {
        }
        finally
        {
            Close();
        }
    }

    void HandledCatch()
    {
        try
        {
            Work();
        }
        catch (IOException e)
        {
            Recover(e);
        }
    }

    void LogAndSwallow()
    {
        try
        {
            Work();
        }
        catch (IOException e) // want: code/log-and-swallow
        {
            logger.LogError(e, "failed");
        }
    }

    void LogAndRethrow()
    {
        try
        {
            Work();
        }
        catch (IOException e)
        {
            logger.LogError(e, "failed");
            throw;
        }
    }

    void DebugPrint()
    {
        Console.WriteLine("here"); // want: code/debug-logging
        logger.LogInformation("started");
    }

    bool RedundantBoolean(bool ready)
    {
        if (ready == true) // want: structure/redundant-boolean
        {
            return Work();
        }
        return ready;
    }

    bool BranchToBoolean(int n)
    {
        if (n > 3) // want: structure/if-else-returns-boolean
        {
            return true;
        }
        else
        {
            return false;
        }
    }

    bool BranchToValue(int n)
    {
        if (n > 3)
        {
            return Work();
        }
        else
        {
            return false;
        }
    }

    void PointlessRethrow()
    {
        try
        {
            Work();
        }
        catch (IOException e) // want: code/pointless-rethrow
        {
            throw;
        }
    }

    void PointlessRethrowByName()
    {
        try
        {
            Work();
        }
        catch (IOException e) // want: code/pointless-rethrow
        {
            throw e;
        }
    }

    void WrapAndRethrow()
    {
        try
        {
            Work();
        }
        catch (IOException e)
        {
            throw new InvalidOperationException("failed", e);
        }
    }

    void BroadCatch()
    {
        try
        {
            Work();
        }
        catch (Exception e) // want: code/broad-except
        {
            Recover(e);
        }
    }

    public static Sample GetInstance() // want: structure/singleton
    {
        return instance;
    }

    void SleepToSynchronise()
    {
        Thread.Sleep(500); // want: code/sleep-to-fix-race
    }
}
